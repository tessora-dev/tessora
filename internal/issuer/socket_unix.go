//go:build unix

package issuer

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type socketIdentity struct {
	dir, socket os.FileInfo
}

func safeAgentFile(info os.FileInfo, kind, forbidden os.FileMode) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Type() == kind && info.Mode().Perm()&forbidden == 0
}

func (id socketIdentity) safe() bool {
	return safeAgentFile(id.dir, os.ModeDir, 0077) && safeAgentFile(id.socket, os.ModeSocket, 0022)
}

func inspectSocket(path string) (socketIdentity, error) {
	var id socketIdentity
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return id, errors.New("absolute clean Unix agent socket path required")
	}
	// Walk from the root so even an intermediate symlink is rejected.
	parent := filepath.Dir(path)
	dir := "/"
	for _, part := range strings.Split(parent, "/") {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return id, errors.New("invalid agent socket directory")
		}
		id.dir = info
	}
	var err error
	id.socket, err = os.Lstat(path)
	if err != nil || !id.safe() {
		return id, errors.New("unsafe agent socket")
	}
	return id, nil
}

func dialAgent(path string, dial func(string, string) (net.Conn, error)) (net.Conn, error) {
	before, err := inspectSocket(path)
	if err != nil {
		return nil, err
	}
	conn, err := dial("unix", path)
	if err != nil {
		return nil, err
	}
	after, err := inspectSocket(path)
	if err != nil || !os.SameFile(before.dir, after.dir) || !os.SameFile(before.socket, after.socket) {
		conn.Close()
		return nil, errors.New("agent socket changed during connection")
	}
	return conn, nil
}
