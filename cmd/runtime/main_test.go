package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoopback(t *testing.T) {
	for address, want := range map[string]bool{
		"127.0.0.1:7410": true, "127.0.0.9:1": true, "[::1]:7410": true, "localhost:7410": true,
		":7410": false, "0.0.0.0:7410": false, "[::]:7410": false, "10.0.0.5:7410": false, "example.com:7410": false, "127.0.0.1": false, "": false,
	} {
		if loopback(address) != want {
			t.Fatal(address)
		}
	}
}

func TestTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	file := &tokenFile{path: path}
	if file.token() != "" {
		t.Fatal("a token without a file")
	}
	if err := file.create(); err != nil {
		t.Fatal(err)
	}
	first := file.token()
	if len(first) < 32 {
		t.Fatal("short token: ", first)
	}
	// An existing file is the pod's token. A second start keeps it.
	if err := (&tokenFile{path: path}).create(); err != nil || (&tokenFile{path: path}).token() != first {
		t.Fatal("the token changed at a restart")
	}
	// A rotation is read without a restart. A broken one admits nobody.
	write := func(text string, age time.Duration) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("a-new-token-of-this-pod\n", time.Second)
	if file.token() != "a-new-token-of-this-pod" {
		t.Fatal("rotation not read: ", file.token())
	}
	write("short", 2*time.Second)
	if file.token() != "" {
		t.Fatal("a short token admits a caller")
	}
	write(strings.Repeat("x", 5000), 3*time.Second)
	if file.token() != "" {
		t.Fatal("an oversized file admits a caller")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if file.token() != "" {
		t.Fatal("a removed file admits a caller")
	}
}

// A rotation that keeps the length and the modification time is still a
// rotation. The old token stops working and the new one works.
func TestTokenRotationWithSameSizeAndTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	file := &tokenFile{path: path}
	write("first-token-of-this-pod")
	if file.token() != "first-token-of-this-pod" {
		t.Fatal("the first token was not read: ", file.token())
	}
	write("other-token-of-the-pod!")
	if file.token() != "other-token-of-the-pod!" {
		t.Fatal("the sidecar still answers with: ", file.token())
	}
}

// An empty file is what an interrupted start leaves behind. The next start
// writes a token into it instead of admitting nobody for the life of the pod.
func TestEmptyTokenFileIsRepairedAtStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	file := &tokenFile{path: path}
	if err := file.create(); err != nil {
		t.Fatal(err)
	}
	if len(file.token()) < 32 {
		t.Fatalf("no usable token after a start: %q", file.token())
	}
}

// shortDir is a directory whose paths fit in a Unix socket address.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// A unix: listener takes the place of a socket only. A file of another kind
// at its path, such as the pod's token, stays and the start is refused.
func TestUnixListenerKeepsAFileThatIsNotASocket(t *testing.T) {
	path := filepath.Join(shortDir(t), "token")
	if err := os.WriteFile(path, []byte("first-token-of-this-pod"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, probes := range []string{"127.0.0.1:0", "0.0.0.0:7411"} {
		local, health, err := listeners("unix:"+path, probes)
		if err == nil {
			local.Close()
			health.Close()
			t.Fatal("listening on a path that held a file, probes ", probes)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "first-token-of-this-pod" {
			t.Fatalf("the file was changed, probes %s: %q %v", probes, data, err)
		}
	}
}

// A socket left by an earlier sidecar of this pod is replaced, as before.
func TestUnixListenerReplacesAStaleSocket(t *testing.T) {
	path := filepath.Join(shortDir(t), "s")
	old, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	old.Close()
	local, health, err := listeners("unix:"+path, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	local.Close()
	health.Close()
}

// A bad probe address is refused before anything at the socket path is touched.
func TestUnixListenerChecksTheProbeAddressFirst(t *testing.T) {
	path := filepath.Join(shortDir(t), "s")
	old, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	old.Close()
	if _, _, err := listeners("unix:"+path, "0.0.0.0:7411"); err == nil {
		t.Fatal("a probe listener outside loopback")
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("the socket was removed for a start that was refused: ", err)
	}
}
