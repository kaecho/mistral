package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The published image runs the binary from /CLIProxyAPI with no arguments and
// keeps its config there. A package or systemd install uses another directory
// (for example /var/lib/cliproxyapi/app), and nothing in the plugin ABI reports
// it: plugin.register hands over the config YAML, not the file path. Writing
// settings therefore has to rediscover the file the same way the host did.
//
// Order: explicit override, the host's -config flag, the image layout, then
// config.yaml next to the working directory (the host's own default).
const (
	defaultConfigPath = "/CLIProxyAPI/config.yaml"
	// configPathEnv pins the path for layouts none of the rules cover (a
	// PostgreSQL- or git-backed config, a container with a custom volume).
	configPathEnv = "CLIPROXY_CONFIG_PATH"
)

var (
	configPathOnce sync.Once
	configPathSeen string
	// configPathOverride lets tests replace the resolved path.
	configPathOverride string
)

// configFilePath is the CPA configuration file this plugin edits when the
// console saves credentials, models, or settings.
func configFilePath() string {
	if configPathOverride != "" {
		return configPathOverride
	}
	configPathOnce.Do(func() {
		configPathSeen = resolveConfigPath()
	})
	return configPathSeen
}

func resolveConfigPath() string {
	if value := strings.TrimSpace(os.Getenv(configPathEnv)); value != "" {
		return value
	}
	if value := configPathFromArgs(os.Args[1:]); value != "" {
		return value
	}
	if isRegularFile(defaultConfigPath) {
		return defaultConfigPath
	}
	if wd, err := os.Getwd(); err == nil {
		candidate := filepath.Join(wd, "config.yaml")
		if isRegularFile(candidate) {
			return candidate
		}
	}
	return defaultConfigPath
}

// configPathFromArgs reads -config / --config in the forms the Go flag package
// accepts: separated, or joined with '='.
func configPathFromArgs(args []string) string {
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

// pluginDataDir holds the request log and the quota cache. It follows the
// config file so a systemd install keeps its data beside its config instead of
// demanding a /CLIProxyAPI tree.
func pluginDataDir() string {
	return filepath.Join(filepath.Dir(configFilePath()), "plugin-data", pluginConfigKey)
}

func requestLogPath() string {
	return filepath.Join(pluginDataDir(), "requests.jsonl")
}

// quotaCacheFilePath is the billing cache. An empty quotaCachePath (the tests
// set it) means "follow the config file".
func quotaCacheFilePath() string {
	if quotaCachePath != "" {
		return quotaCachePath
	}
	return filepath.Join(pluginDataDir(), "quota.json")
}
