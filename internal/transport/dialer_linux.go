//go:build linux

package transport

import "syscall"

const (
	// Linux TCP_USER_TIMEOUT socket option number (include/uapi/linux/tcp.h).
	linuxTCPUserTimeoutOpt = 18
	// defaultTCPUserTimeoutMs bounds unACKed TCP writes to 25 seconds instead
	// of Linux's default ~15-minute tcp_retries2=15 stall.
	defaultTCPUserTimeoutMs = 25000
)

func socketControl(_, _ string, rawConn syscall.RawConn) error {
	var sockErr error
	if err := rawConn.Control(func(fd uintptr) {
		sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, linuxTCPUserTimeoutOpt, defaultTCPUserTimeoutMs)
	}); err != nil {
		return err
	}
	// Best-effort: ignore unsupported socket families (e.g. Unix sockets in tests).
	_ = sockErr
	return nil
}
