package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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
	dir, err := os.MkdirTemp("/tmp", "rt")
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

// A start touches the token path and nothing else in the shared directory.
// A file beside the token, whatever its name, keeps its content.
func TestTokenStartKeepsOtherFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	for _, name := range []string{"token.new", "token.tmp", ".token"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("not yours"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := (&tokenFile{path: path}).create(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatal("files in the token directory after a start: ", entries)
	}
	for _, name := range []string{"token.new", "token.tmp", ".token"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "not yours" {
			t.Fatalf("%s was changed: %q %v", name, data, err)
		}
	}
}

// A token that is a link, as a mounted Secret is, belongs to whoever made
// the link. A start does not put a file of its own in its place, even while
// the link's target is empty.
func TestTokenStartKeepsALink(t *testing.T) {
	dir := t.TempDir()
	target, path := filepath.Join(dir, "current"), filepath.Join(dir, "token")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	file := &tokenFile{path: path}
	if err := file.create(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced: ", info, err)
	}
	if err := os.WriteFile(target, []byte("token-behind-the-link"), 0o644); err != nil {
		t.Fatal(err)
	}
	if file.token() != "token-behind-the-link" {
		t.Fatal("the token behind the link was not read: ", file.token())
	}
}

// The worker may run as another user, so it must be able to read the token
// the sidecar wrote.
func TestTokenIsReadableByTheWorker(t *testing.T) {
	for _, before := range []func(string){
		func(string) {},
		func(path string) { os.WriteFile(path, nil, 0o600) },
	} {
		path := filepath.Join(t.TempDir(), "token")
		before(path)
		if err := (&tokenFile{path: path}).create(); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
			t.Fatal("mode of the token file: ", info.Mode(), err)
		}
	}
}

// A pipe at the token path admits nobody and holds no request.
func TestTokenPathThatIsAPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
	answer := make(chan string, 1)
	go func() { answer <- (&tokenFile{path: path}).token() }()
	select {
	case got := <-answer:
		if got != "" {
			t.Fatal("a pipe gave a token: ", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading the token waits on a pipe")
	}
}

// The longest token is 4096 bytes. One more byte admits nobody.
func TestTokenLengthLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	file := &tokenFile{path: path}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 4096)), 0o644); err != nil {
		t.Fatal(err)
	}
	if len(file.token()) != 4096 {
		t.Fatal("a token of 4096 bytes was refused")
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 4097)), 0o644); err != nil {
		t.Fatal(err)
	}
	if file.token() != "" {
		t.Fatal("a token of 4097 bytes was accepted")
	}
}

// dialable says whether something answers on a Unix socket.
func dialable(path string) bool {
	c, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// A second start on the addresses of a running sidecar is refused, and the
// running one stays reachable, whether the second asks for the same probe
// address or for another.
func TestUnixListenerKeepsASocketInUse(t *testing.T) {
	path := filepath.Join(shortDir(t), "s")
	local, health, err := listeners("unix:"+path, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	defer health.Close()
	for _, probes := range []string{health.Addr().String(), "127.0.0.1:0"} {
		second, third, err := listeners("unix:"+path, probes)
		if err == nil {
			second.Close()
			third.Close()
			t.Fatal("a second start took the socket, probes ", probes)
		}
		if !dialable(path) {
			t.Fatal("the running sidecar is no longer reachable, probes ", probes)
		}
	}
}

// A socket is replaced only when it refuses a connection. One that this
// process may not connect to, or that is of another kind, may be in use.
func TestUnixListenerKeepsASocketItCannotTry(t *testing.T) {
	for name, open := range map[string]func(path string) (func() error, error){
		"no permission": func(path string) (func() error, error) {
			l, err := net.Listen("unix", path)
			if err != nil {
				return nil, err
			}
			return l.Close, os.Chmod(path, 0)
		},
		"datagram": func(path string) (func() error, error) {
			c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
			if err != nil {
				return nil, err
			}
			return c.Close, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := shortDir(t)
			path := filepath.Join(dir, "s")
			closing, err := open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer closing()
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			root := func() {}
			if name == "no permission" {
				root = ordinaryUser(t, dir)
			}
			local, health, err := listeners("unix:"+path, "127.0.0.1:0")
			root()
			if err == nil {
				local.Close()
				health.Close()
				t.Fatal("a start took the socket")
			}
			if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) {
				t.Fatal("the socket was removed: ", err)
			}
		})
	}
}

// ordinaryUser makes a test that runs as root act as another user until the
// returned function is called, because root may connect to any socket. The
// other user may write to dir, so a removal there would succeed.
func ordinaryUser(t *testing.T, dir string) func() {
	t.Helper()
	if os.Geteuid() != 0 {
		return func() {}
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Seteuid(65534); err != nil {
		t.Fatal(err)
	}
	back := func() {
		if err := syscall.Seteuid(0); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(back)
	return back
}

// A start that is refused because the probe port is taken leaves the socket
// of an earlier start where it is.
func TestUnixListenerOpensTheProbeListenerFirst(t *testing.T) {
	path := filepath.Join(shortDir(t), "s")
	old, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	old.Close()
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if _, _, err := listeners("unix:"+path, taken.Addr().String()); err == nil {
		t.Fatal("a probe listener on a taken port")
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("the socket was removed for a start that was refused: ", err)
	}
}

// Starts that find no token at the same moment end with one token, and
// each of them reads that one.
func TestTokenStartsAtOnceAgreeOnOneToken(t *testing.T) {
	for round := 0; round < 50; round++ {
		path := filepath.Join(t.TempDir(), "token")
		read := make([]string, 8)
		var starts sync.WaitGroup
		for i := range read {
			starts.Add(1)
			go func() {
				defer starts.Done()
				file := &tokenFile{path: path}
				if err := file.create(); err != nil {
					t.Error(err)
				}
				read[i] = file.token()
			}()
		}
		starts.Wait()
		for _, got := range read {
			if len(got) < 32 || got != read[0] {
				t.Fatalf("round %d: the starts read %q", round, read)
			}
		}
	}
}
