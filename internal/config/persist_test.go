package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func assertNoStrayTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("stray temp file left behind in %s: %s", dir, entry.Name())
		}
	}
}

func TestWriteFileAtomicRenameFallbackEBUSYAndEXDEV(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		errno syscall.Errno
	}{
		{name: "ebusy_bind_mount", errno: syscall.EBUSY},
		{name: "exdev_cross_device", errno: syscall.EXDEV},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			target := filepath.Join(dir, "config.yaml")
			initial := "plugins:\n  configs:\n    mistral:\n      enabled: true\n      padding: \"this-is-a-longer-original-payload-to-verify-truncation\"\n"
			if err := os.WriteFile(target, []byte(initial), 0o640); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" {
				if err := os.Chmod(target, 0o640); err != nil {
					t.Fatal(err)
				}
			}

			renameCalled := 0
			ops := atomicFileOps{
				rename: func(oldpath, newpath string) error {
					renameCalled++
					return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: tc.errno}
				},
			}

			updated := "plugins:\n  configs:\n    mistral:\n      enabled: true\n"
			if err := writeFileAtomicWithOps(target, []byte(updated), 0o640, ops); err != nil {
				t.Fatalf("writeFileAtomicWithOps(%v) failed: %v", tc.errno, err)
			}
			if renameCalled != 1 {
				t.Fatalf("renameCalled = %d, want 1", renameCalled)
			}

			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != updated {
				t.Fatalf("content = %q, want %q", string(got), updated)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				if perm := info.Mode().Perm(); perm != 0o640 {
					t.Fatalf("mode = %o, want 0640", perm)
				}
			}
			assertNoStrayTempFiles(t, dir)

			// Verify empty payload (e.g. telemetry Clear) truncates cleanly in-place.
			if err := writeFileAtomicWithOps(target, nil, 0o640, ops); err != nil {
				t.Fatalf("empty payload fallback failed: %v", err)
			}
			got, err = os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 {
				t.Fatalf("expected truncated file, got %d bytes", len(got))
			}
			assertNoStrayTempFiles(t, dir)
		})
	}
}

func TestWriteFileAtomicRenameErrorPropagationAndCleanup(t *testing.T) {
	t.Parallel()

	t.Run("non_bind_mount_rename_error_does_not_fallback", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		target := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}

		openCalled := false
		ops := atomicFileOps{
			rename: func(oldpath, newpath string) error {
				return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EIO}
			},
			openFile: func(name string, flag int, perm fs.FileMode) (*os.File, error) {
				openCalled = true
				return os.OpenFile(name, flag, perm)
			},
		}

		err := writeFileAtomicWithOps(target, []byte("updated"), 0o600, ops)
		if !errors.Is(err, syscall.EIO) {
			t.Fatalf("err = %v, want EIO", err)
		}
		if openCalled {
			t.Fatal("in-place fallback must not run for non-EBUSY/EXDEV rename errors")
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "original" {
			t.Fatalf("target modified on non-fallback error: %q", string(got))
		}
		assertNoStrayTempFiles(t, dir)
	})

	t.Run("fallback_write_failure_surfaces_error_and_cleans_tmp", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		target := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}

		ops := atomicFileOps{
			rename: func(oldpath, newpath string) error {
				return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EBUSY}
			},
			openFile: func(name string, _ int, _ fs.FileMode) (*os.File, error) {
				return nil, &os.PathError{Op: "open", Path: name, Err: syscall.EROFS}
			},
		}

		err := writeFileAtomicWithOps(target, []byte("updated"), 0o600, ops)
		if !errors.Is(err, syscall.EROFS) {
			t.Fatalf("err = %v, want EROFS", err)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "original" {
			t.Fatalf("target unexpectedly changed: %q", string(got))
		}
		assertNoStrayTempFiles(t, dir)
	})
}

func TestWriteFileAtomicCreateTempReadOnlyDirFallback(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
	}{
		{name: "eacces", err: syscall.EACCES},
		{name: "erofs", err: syscall.EROFS},
		{name: "eperm", err: syscall.EPERM},
		{name: "err_permission", err: fs.ErrPermission},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			target := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(target, []byte("before-content-longer"), 0o600); err != nil {
				t.Fatal(err)
			}

			ops := atomicFileOps{
				createTemp: func(d, pattern string) (*os.File, error) {
					return nil, &os.PathError{Op: "open", Path: filepath.Join(d, pattern), Err: tc.err}
				},
			}

			// Existing writable target succeeds via in-place fallback.
			if err := writeFileAtomicWithOps(target, []byte("after"), 0o600, ops); err != nil {
				t.Fatalf("existing target fallback failed: %v", err)
			}
			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "after" {
				t.Fatalf("content = %q, want %q", string(got), "after")
			}
			assertNoStrayTempFiles(t, dir)

			// Non-existent target (e.g. .mistral.bak in read-only dir) returns original error without creating file.
			missing := filepath.Join(dir, "config.yaml.mistral.bak")
			err = writeFileAtomicWithOps(missing, []byte("backup"), 0o600, ops)
			if !errors.Is(err, tc.err) {
				t.Fatalf("missing target err = %v, want %v", err, tc.err)
			}
			if _, statErr := os.Stat(missing); !os.IsNotExist(statErr) {
				t.Fatalf("expected missing target not to be created, statErr=%v", statErr)
			}
			assertNoStrayTempFiles(t, dir)
		})
	}
}

func TestStorePersistBindMountFallbackAndNonFatalBackup(t *testing.T) {
	t.Parallel()

	initial := "plugins:\n  configs:\n    other:\n      enabled: true\n    mistral:\n      enabled: true\n      priority: 100\n"

	for _, errno := range []syscall.Errno{syscall.EBUSY, syscall.EXDEV} {
		t.Run("rename_"+errno.Error(), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(initial), 0o640); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" {
				if err := os.Chmod(cfgPath, 0o640); err != nil {
					t.Fatal(err)
				}
			}

			store := NewStore(NewPathResolver(PathOptions{ConfigPathOverride: cfgPath}))
			store.fileOps = atomicFileOps{
				rename: func(oldpath, newpath string) error {
					return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errno}
				},
			}

			_, err := store.Mutate(func(s *Settings) error {
				s.FirstByteRetries = 1
				s.AffinityRotateOnTimeout = true
				return nil
			})
			if err != nil {
				t.Fatalf("Store.Mutate under %v failed: %v", errno, err)
			}

			raw, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), "other:") {
				t.Fatalf("sibling plugin lost:\n%s", string(raw))
			}
			parsed := ParseSettings(raw)
			if parsed.FirstByteRetries != 1 || !parsed.AffinityRotateOnTimeout {
				t.Fatalf("persisted settings mismatch: %#v", parsed)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(cfgPath)
				if err != nil {
					t.Fatal(err)
				}
				if perm := info.Mode().Perm(); perm != 0o640 {
					t.Fatalf("mode = %o, want 0640", perm)
				}
			}
			assertNoStrayTempFiles(t, dir)
		})
	}

	t.Run("mocked_read_only_parent_dir_backup_non_fatal", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}

		store := NewStore(NewPathResolver(PathOptions{ConfigPathOverride: cfgPath}))
		store.fileOps = atomicFileOps{
			createTemp: func(d, pattern string) (*os.File, error) {
				return nil, &os.PathError{Op: "open", Path: filepath.Join(d, pattern), Err: syscall.EROFS}
			},
		}

		_, err := store.Mutate(func(s *Settings) error {
			s.StreamIdleSeconds = 180
			return nil
		})
		if err != nil {
			t.Fatalf("Store.Mutate failed when parent dir read-only: %v", err)
		}
		if _, statErr := os.Stat(cfgPath + ".mistral.bak"); !os.IsNotExist(statErr) {
			t.Fatalf("backup should be skipped non-fatally on read-only dir, statErr=%v", statErr)
		}
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := ParseSettings(raw).StreamIdleSeconds; got != 180 {
			t.Fatalf("StreamIdleSeconds = %d, want 180", got)
		}
		assertNoStrayTempFiles(t, dir)
	})

	t.Run("unix_real_read_only_parent_dir", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("real 0555 directory permission enforcement requires non-root POSIX")
		}
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(dir, 0o755)
		})

		store := NewStore(NewPathResolver(PathOptions{ConfigPathOverride: cfgPath}))
		_, err := store.Mutate(func(s *Settings) error {
			s.CooldownSeconds = 45
			return nil
		})
		if err != nil {
			t.Fatalf("Store.Mutate failed in 0555 directory with writable config.yaml: %v", err)
		}
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := ParseSettings(raw).CooldownSeconds; got != 45 {
			t.Fatalf("CooldownSeconds = %d, want 45", got)
		}
		assertNoStrayTempFiles(t, dir)
	})
}
