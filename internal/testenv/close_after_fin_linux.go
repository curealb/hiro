package testenv

import (
	"net"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// CloseAfterFIN models a server closing a connection while a large request is
// still arriving. An immediate abort can discard the FIN before it reaches the
// client. Wait for Linux to acknowledge the half-close before resetting the
// socket with unread data. Unlike a graceful shutdown this never drains the body.
func CloseAfterFIN(t *testing.T, conn *net.TCPConn) {
	t.Helper()
	defer conn.Close()
	if err := conn.CloseWrite(); err != nil {
		t.Errorf("send FIN: %v", err)
		return
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Errorf("get TCP connection: %v", err)
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var info *unix.TCPInfo
		var readErr error
		if err := raw.Control(func(fd uintptr) {
			info, readErr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		}); err != nil {
			t.Errorf("inspect TCP connection: %v", err)
			return
		}
		if readErr != nil {
			t.Errorf("read TCP_INFO: %v", readErr)
			return
		}
		if info.State != unix.BPF_TCP_FIN_WAIT1 {
			break
		}
		if time.Now().After(deadline) {
			t.Error("peer did not acknowledge FIN")
			return
		}
		time.Sleep(time.Millisecond)
	}
	if err := conn.SetLinger(0); err != nil {
		t.Errorf("enable abortive close: %v", err)
	}
}
