package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kaecho/mistral/internal/abi"
)

const (
	// DefaultConfigPath is the default config path in the published CPA image.
	DefaultConfigPath = "/CLIProxyAPI/config.yaml"
	// ConfigPathEnv overrides the CPA config file path when set.
	ConfigPathEnv = "CLIPROXY_CONFIG_PATH"
)

// PathResolver resolves the CPA config.yaml path and derived plugin-data paths
// without package-level globals so tests can run in parallel.
type PathResolver struct {
	mu                sync.Mutex
	resolved          bool
	cachedConfigPath  string
	configOverride    string
	quotaPathOverride string
	defaultPath       string
	getenv            func(string) string
	args              []string
	getwd             func() (string, error)
}

// PathOptions configures a PathResolver.
type PathOptions struct {
	ConfigPathOverride string
	QuotaPathOverride  string
	DefaultConfigPath  string
	Getenv             func(string) string
	Args               []string
	Getwd              func() (string, error)
}

// NewPathResolver creates a PathResolver with OS defaults for any omitted field.
func NewPathResolver(opts PathOptions) *PathResolver {
	defPath := opts.DefaultConfigPath
	if defPath == "" {
		defPath = DefaultConfigPath
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	args := opts.Args
	if args == nil && len(os.Args) > 1 {
		args = os.Args[1:]
	}
	getwd := opts.Getwd
	if getwd == nil {
		getwd = os.Getwd
	}
	return &PathResolver{
		configOverride:    strings.TrimSpace(opts.ConfigPathOverride),
		quotaPathOverride: strings.TrimSpace(opts.QuotaPathOverride),
		defaultPath:       defPath,
		getenv:            getenv,
		args:              args,
		getwd:             getwd,
	}
}

// ConfigPath returns the resolved CPA config.yaml path.
func (r *PathResolver) ConfigPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.configOverride != "" {
		return r.configOverride
	}
	if r.resolved {
		return r.cachedConfigPath
	}
	r.cachedConfigPath = r.resolveLocked()
	r.resolved = true
	return r.cachedConfigPath
}

func (r *PathResolver) resolveLocked() string {
	if value := strings.TrimSpace(r.getenv(ConfigPathEnv)); value != "" {
		return value
	}
	if value := ConfigPathFromArgs(r.args); value != "" {
		return value
	}
	if isRegularFile(r.defaultPath) {
		return r.defaultPath
	}
	if wd, err := r.getwd(); err == nil {
		candidate := filepath.Join(wd, "config.yaml")
		if isRegularFile(candidate) {
			return candidate
		}
	}
	return r.defaultPath
}

// PluginDataDir returns <config-dir>/plugin-data/mistral.
func (r *PathResolver) PluginDataDir() string {
	return filepath.Join(filepath.Dir(r.ConfigPath()), "plugin-data", abi.PluginConfigKey)
}

// RequestLogPath returns <plugin-data>/requests.jsonl.
func (r *PathResolver) RequestLogPath() string {
	return filepath.Join(r.PluginDataDir(), "requests.jsonl")
}

// QuotaCachePath returns the quota.json path (or explicit override).
func (r *PathResolver) QuotaCachePath() string {
	r.mu.Lock()
	override := r.quotaPathOverride
	r.mu.Unlock()
	if override != "" {
		return override
	}
	return filepath.Join(r.PluginDataDir(), "quota.json")
}

// ConfigPathFromArgs extracts -config or --config from CLI arguments.
func ConfigPathFromArgs(args []string) string {
	for index := 0; index < len(args); index++ {
		name, value, joined := strings.Cut(args[index], "=")
		if name != "-config" && name != "--config" {
			continue
		}
		if joined {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
			continue
		}
		if index+1 >= len(args) {
			continue
		}
		next := strings.TrimSpace(args[index+1])
		if next == "" || strings.HasPrefix(next, "-") {
			continue
		}
		return next
	}
	return ""
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Store owns in-memory settings and serialized atomic persistence to config.yaml.
type Store struct {
	stateMu   sync.RWMutex
	state     Settings
	persistMu sync.Mutex
	paths     *PathResolver
}

// NewStore creates a Settings Store backed by paths.
func NewStore(paths *PathResolver) *Store {
	if paths == nil {
		paths = NewPathResolver(PathOptions{})
	}
	return &Store{
		state: DefaultSettings(),
		paths: paths,
	}
}

// Paths returns the resolver used by this store.
func (s *Store) Paths() *PathResolver {
	return s.paths
}

// Get returns a deep copy of the active Settings.
func (s *Store) Get() Settings {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.state.Clone()
}

// Set replaces the active in-memory Settings (e.g. on plugin.register/reconfigure).
// It acquires persistMu so an in-flight admin write cannot race with reconfigure.
func (s *Store) Set(next Settings) {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	s.stateMu.Lock()
	s.state = next.Clone()
	s.stateMu.Unlock()
}

// SetImmediate replaces in-memory settings without taking persistMu (used when
// the caller already holds persistMu or in unit tests).
func (s *Store) setLocked(next Settings) {
	s.stateMu.Lock()
	s.state = next.Clone()
	s.stateMu.Unlock()
}

// Mutate serializes a read-modify-persist-commit cycle under persistMu so
// concurrent admin updates never lose changes or tear config.yaml.
func (s *Store) Mutate(fn func(*Settings) error) (Settings, error) {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	next := s.Get()
	if err := fn(&next); err != nil {
		return Settings{}, err
	}
	if err := s.persistLocked(next); err != nil {
		return Settings{}, err
	}
	s.setLocked(next)
	return next.Clone(), nil
}

// Persist writes next into the resolved CPA config.yaml atomically while
// creating a .mistral.bak backup and preserving file permissions (or 0o600 for new files).
func (s *Store) Persist(next Settings) error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	return s.persistLocked(next)
}

func (s *Store) persistLocked(next Settings) error {
	path := s.paths.ConfigPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read CPA config %s: %w (set %s if the host keeps it elsewhere)", path, err, ConfigPathEnv)
	}
	mode := fs.FileMode(0o600)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode().Perm()
		if mode == 0 {
			mode = 0o600
		}
	}
	updated, err := ReplacePluginBlock(raw, next)
	if err != nil {
		return fmt.Errorf("%w in %s", err, path)
	}
	// Write a backup before modifying config.yaml; best-effort on permission-constrained dirs
	// unless atomic write itself fails.
	backupPath := path + ".mistral.bak"
	_ = writeFileAtomic(backupPath, raw, 0o600)

	if err := writeFileAtomic(path, updated, mode); err != nil {
		return fmt.Errorf("write CPA config %s: %w", path, err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
