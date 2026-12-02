package codexdaemon

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkSocket() error {
	parent := filepath.Dir(daemonSocket)
	for _, path := range []string{filepath.Dir(parent), parent} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&0022 != 0 {
			return errors.New("unsafe daemon endpoint parent")
		}
	}
	target, err := filepath.EvalSymlinks(daemonSocket)
	const dir = "/tmp/codex-daemon-0"
	if err != nil || filepath.Dir(target) != dir {
		return errors.New("unexpected daemon endpoint")
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode() != os.ModeSocket|0600 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("unsafe daemon socket")
	}
	info, err = os.Stat(dir)
	if err != nil || info.Mode() != os.ModeDir|0700 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("unsafe daemon socket directory")
	}
	return nil
}

func checkPeer(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var peerErr error
	if err := raw.Control(func(fd uintptr) { cred, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return err
	}
	if peerErr != nil {
		return peerErr
	}
	trusted, err := os.Stat("/root/.local/bin/codex")
	if err != nil {
		return err
	}
	peer, err := os.Stat("/proc/" + strconv.Itoa(int(cred.Pid)) + "/exe")
	if err != nil {
		return err
	}
	if !peerMatches(cred.Uid, trusted, peer) {
		return errors.New("daemon peer does not match installed Codex")
	}
	return nil
}

func peerMatches(uid uint32, trusted, peer os.FileInfo) bool {
	return uid == 0 && trusted.Mode().IsRegular() && trusted.Mode().Perm()&0111 != 0 &&
		trusted.Mode().Perm()&0022 == 0 && os.SameFile(trusted, peer)
}
