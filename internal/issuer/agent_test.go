//go:build unix

package issuer

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func agentExample() string {
	sum := sha256.Sum256([]byte("synthetic registry for issuer agent test only"))
	return "tessora/candidate/v1\n0.6.2\n" +
		"c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba\n" +
		"a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a\n" +
		hex.EncodeToString(sum[:]) + "\n"
}

func agentTestKey(t *testing.T, ring agent.Agent) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := ring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(pub)
}

func agentSocket(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "p")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		l.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			serve(c)
			c.Close()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		<-done
	})
	return path
}

type observedAgent struct {
	agent.Agent
	t      *testing.T
	calls  atomic.Int32
	change func(*ssh.Signature)
}

func (a *observedAgent) List() ([]*agent.Key, error) {
	a.t.Error("unexpected key enumeration")
	return nil, nil
}

func (a *observedAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	a.calls.Add(1)
	sig, err := a.Agent.Sign(key, data)
	if err == nil && a.change != nil {
		a.change(sig)
	}
	return sig, err
}

func TestAgentSign(t *testing.T) {
	a := &observedAgent{Agent: agent.NewKeyring(), t: t}
	agentTestKey(t, a)
	key := agentTestKey(t, a)
	path := agentSocket(t, func(c net.Conn) { agent.ServeAgent(a, c) })
	msg := agentExample()
	got, err := Sign(path, key, []byte(msg))
	pub, _ := hex.DecodeString(key)
	sig, decodeErr := hex.DecodeString(got)
	if err != nil || decodeErr != nil || hex.EncodeToString(sig) != got ||
		!ed25519.Verify(pub, []byte(msg), sig) || a.calls.Load() != 1 {
		t.Fatalf("expected one verified lowercase signature, got error %v", err)
	}

	t.Setenv("SSH_AUTH_SOCK", path)
	reject := func(socket, public, input string) {
		t.Helper()
		if out, err := Sign(socket, public, []byte(input)); err == nil || out != "" {
			t.Error("expected rejection without signature")
		}
	}
	for _, socket := range []string{"", "relative", "@abstract", path + "\x00suffix"} {
		reject(socket, key, msg)
	}
	for _, bad := range []string{"", key[2:], "A" + key[1:], "g" + key[1:], strings.Repeat("0", 64)} {
		reject(path, bad, msg)
	}
	lines := strings.Split(msg, "\n")
	for _, i := range []int{0, 1, 2, 3} {
		reject(path, key, strings.Replace(msg, lines[i], "1"+lines[i][1:], 1))
	}
	for _, bad := range []string{"", "arbitrary", msg[:len(msg)-1], msg + "\n", strings.ReplaceAll(msg, "\n", "\r\n"),
		strings.TrimSuffix(msg, "\n") + " ", strings.Replace(msg, lines[4], "A"+lines[4][1:], 1),
		strings.Replace(msg, lines[4], "z"+lines[4][1:], 1)} {
		reject(path, key, bad)
	}
	if a.calls.Load() != 1 {
		t.Fatal("invalid request reached agent")
	}
	reject(path, agentTestKey(t, agent.NewKeyring()), msg)
	if a.calls.Load() != 2 {
		t.Fatal("expected one request for absent key")
	}
}

func TestAgentReplies(t *testing.T) {
	for name, change := range map[string]func(*ssh.Signature){
		"algorithm": func(s *ssh.Signature) { s.Format = ssh.KeyAlgoRSA },
		"corrupt":   func(s *ssh.Signature) { s.Blob[0] ^= 1 },
		"short":     func(s *ssh.Signature) { s.Blob = s.Blob[:63] },
		"trailing":  func(s *ssh.Signature) { s.Rest = []byte{1} },
	} {
		t.Run(name, func(t *testing.T) {
			a := &observedAgent{Agent: agent.NewKeyring(), t: t, change: change}
			key := agentTestKey(t, a)
			path := agentSocket(t, func(c net.Conn) { agent.ServeAgent(a, c) })
			if out, err := Sign(path, key, []byte(agentExample())); err == nil || out != "" || a.calls.Load() != 1 {
				t.Fatal("expected rejection of altered response")
			}
		})
	}
}

func TestAgentProtocol(t *testing.T) {
	key := agentTestKey(t, agent.NewKeyring())
	path := agentSocket(t, func(c net.Conn) {
		c.Write([]byte{0, 0, 0, 1, 6}) // SSH_AGENT_SUCCESS instead of a signature
		io.Copy(io.Discard, c)
	})
	if out, err := Sign(path, key, []byte(agentExample())); err == nil || out != "" {
		t.Fatal("unexpected response accepted")
	}
	silent := agentSocket(t, func(c net.Conn) {
		c.SetDeadline(time.Now().Add(3 * time.Second))
		io.Copy(io.Discard, c)
	})
	start := time.Now()
	out, err := signWithTimeout(silent, key, []byte(agentExample()), 100*time.Millisecond)
	if err == nil || out != "" || time.Since(start) < 100*time.Millisecond || time.Since(start) >= 2*time.Second {
		t.Fatal("silent agent did not time out")
	}
}

func TestAgentSocketPaths(t *testing.T) {
	path := agentSocket(t, func(net.Conn) { t.Error("unexpected connection") })
	dir := filepath.Dir(path)
	link := filepath.Join(dir, "l")
	alias := filepath.Join(filepath.Dir(dir), "a")
	for name, target := range map[string]string{link: path, alias: dir} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "s", "@abstract", path + "\x00", path + "/", dir + "/./s", dir + "/../p/s", dir, file, path + "x", link, filepath.Join(alias, "s")} {
		_, err := dialAgent(bad, func(string, string) (net.Conn, error) {
			t.Fatalf("dial reached for %q", bad)
			return nil, nil
		})
		if err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAgentSocketSwap(t *testing.T) {
	for _, target := range []string{"socket", "parent"} {
		t.Run(target, func(t *testing.T) {
			path := agentSocket(t, func(c net.Conn) {
				c.SetReadDeadline(time.Now().Add(time.Second))
				if n, err := io.Copy(io.Discard, c); n != 0 || err != nil {
					t.Errorf("received %d bytes, %v", n, err)
				}
			})
			var other string
			if target == "socket" {
				other = agentSocket(t, func(net.Conn) { t.Error("unexpected connection") })
			}
			conn, err := dialAgent(path, func(network, address string) (net.Conn, error) {
				c, err := net.Dial(network, address)
				if err != nil {
					t.Fatal(err)
				}
				if target == "parent" {
					// Keep the socket inode, replacing only its private directory.
					dir := filepath.Dir(path)
					if err := os.Rename(dir, dir+"2"); err != nil {
						c.Close()
						t.Fatal(err)
					}
					if err := os.Mkdir(dir, 0700); err != nil {
						c.Close()
						t.Fatal(err)
					}
					other = filepath.Join(dir+"2", filepath.Base(path))
				}
				if err := os.Rename(other, path); err != nil {
					c.Close()
					t.Fatal(err)
				}
				return c, nil
			})
			if conn != nil {
				conn.Close()
				t.Fatal("returned replaced connection")
			}
			if err == nil {
				t.Fatal("replacement undetected")
			}
		})
	}
}

// Exercise unsafe modes and foreign owners without changing permissions or ownership.
type agentFileInfo struct {
	os.FileInfo
	mode os.FileMode
	uid  uint32
}

func (f agentFileInfo) Mode() os.FileMode { return f.mode }
func (f agentFileInfo) Sys() any          { return &syscall.Stat_t{Uid: f.uid} }

func TestAgentSocketPermissions(t *testing.T) {
	uid := uint32(os.Geteuid())
	var dir, socket agentFileInfo
	for _, tc := range []struct {
		dirMode, socketMode os.FileMode
		dirUID, socketUID   uint32
		want                bool
	}{
		{0700, 0600, uid, uid, true},
		{0500, 0755, uid, uid, true},
		{0710, 0600, uid, uid, false},
		{0704, 0600, uid, uid, false},
		{0700, 0620, uid, uid, false},
		{0700, 0602, uid, uid, false},
		{0700, 0600, uid + 1, uid, false},
		{0700, 0600, uid, uid + 1, false},
	} {
		dir.mode, dir.uid = os.ModeDir|tc.dirMode, tc.dirUID
		socket.mode, socket.uid = os.ModeSocket|tc.socketMode, tc.socketUID
		if (socketIdentity{dir, socket}).safe() != tc.want {
			t.Errorf("unexpected permission result for %+v", tc)
		}
	}
}
