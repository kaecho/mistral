package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

type atomicFileOps struct {
	mkdirAll   func(path string, perm fs.FileMode) error
	createTemp func(dir, pattern string) (*os.File, error)
	rename     func(oldpath, newpath string) error
	remove     func(name string) error
	openFile   func(name string, flag int, perm fs.FileMode) (*os.File, error)
	stat       func(name string) (fs.FileInfo, error)
}

func (ops atomicFileOps) withDefaults() atomicFileOps {
	if ops.mkdirAll == nil {
		ops.mkdirAll = os.MkdirAll
	}
	if ops.createTemp == nil {
		ops.createTemp = os.CreateTemp
	}
	if ops.rename == nil {
		ops.rename = os.Rename
	}
	if ops.remove == nil {
		ops.remove = os.Remove
	}
	if ops.openFile == nil {
		ops.openFile = os.OpenFile
	}
	if ops.stat == nil {
		ops.stat = os.Stat
	}
	return ops
}

// WriteFileAtomic writes data to path atomically via a same-directory temporary
// file, fsync, and rename. When path is a Docker single-file bind-mount (rename
// fails with EBUSY/EXDEV) or resides inside a read-only parent directory
// (CreateTemp fails with EACCES/EPERM/EROFS while path already exists), it
// cleans up any temporary file and falls back to an fsynced in-place overwrite.
// Callers must serialize concurrent writes to the same path.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	return writeFileAtomicWithOps(path, data, perm, atomicFileOps{})
}

func writeFileAtomicWithOps(path string, data []byte, perm fs.FileMode, ops atomicFileOps) error {
	ops = ops.withDefaults()
	dir := filepath.Dir(path)
	if err := ops.mkdirAll(dir, 0o755); err != nil {
		if isTempDirWriteError(err) && isRegularFileWith(ops.stat, path) {
			return writeFileInPlaceWithOps(path, data, perm, ops)
		}
		return err
	}

	tmp, err := ops.createTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		if isTempDirWriteError(err) && isRegularFileWith(ops.stat, path) {
			return writeFileInPlaceWithOps(path, data, perm, ops)
		}
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = ops.remove(tmpPath)
		}
	}()

	if len(data) > 0 {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return err
		}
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

	if err := ops.rename(tmpPath, path); err != nil {
		if isBindMountRenameError(err) {
			_ = ops.remove(tmpPath)
			cleanup = false
			return writeFileInPlaceWithOps(path, data, perm, ops)
		}
		return err
	}
	cleanup = false
	return nil
}

func writeFileInPlaceWithOps(path string, data []byte, perm fs.FileMode, ops atomicFileOps) error {
	f, err := ops.openFile(path, os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if len(data) > 0 {
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func isBindMountRenameError(err error) bool {
	return errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EXDEV)
}

func isTempDirWriteError(err error) bool {
	return errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EROFS)
}

func isRegularFileWith(statFn func(string) (fs.FileInfo, error), path string) bool {
	info, err := statFn(path)
	return err == nil && info.Mode().IsRegular()
}
