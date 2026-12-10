//go:build !linux

package transport

import "syscall"

func socketControl(_, _ string, _ syscall.RawConn) error {
	return nil
}
