package verify

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// This tests protocol compatibility only. Neither the temporary public
// registry nor its test fingerprint is an independent delivery.
func TestIssuerCLI(t *testing.T) {
	root, archive := os.Getenv("TESSORA_VERIFY_ROOT"), os.Getenv("TESSORA_ARCHIVE")
	if root == "" || archive == "" || runtime.GOOS == "windows" {
		t.Skip("requires consolidated parent, its spec and Unix agent sockets")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "issuer")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", exe, "../../cmd/tessora-issuer")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build issuer %v: %s", err, b)
	}
	keys := fixtureKeys(readTree(root))
	var entries []object
	for _, v := range keys {
		entries = append(entries, v)
	}
	raw := canon(entries)
	registry := filepath.Join(dir, "test-only.json")
	must(t, os.WriteFile(registry, raw, 0600))
	pin := digest(raw)

	pub, secret, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	a := agent.NewKeyring()
	must(t, a.Add(agent.AddedKey{PrivateKey: secret}))
	key, err := ssh.NewPublicKey(pub)
	must(t, err)
	private, err := filepath.EvalSymlinks(dir)
	must(t, err)
	private = filepath.Join(private, "a")
	must(t, os.Mkdir(private, 0700))
	socket := filepath.Join(private, "s")
	listener, err := net.Listen("unix", socket)
	must(t, err)
	must(t, os.Chmod(socket, 0600))
	done := make(chan struct{})
	var requests atomic.Int32
	var onConnect atomic.Pointer[func()]
	var lastAudit string
	go func() {
		defer close(done)
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			requests.Add(1)
			if fn := onConnect.Swap(nil); fn != nil {
				(*fn)()
			}
			c.SetDeadline(time.Now().Add(10 * time.Second))
			agent.ServeAgent(a, c)
			c.Close()
		}
	}()
	t.Cleanup(func() { listener.Close(); <-done })

	call := func(want int, input []byte, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, exe, args...)
		c.Env = []string{"SSH_AUTH_SOCK=" + socket}
		c.Stdin = bytes.NewReader(input)
		var log bytes.Buffer
		c.Stderr = &log
		data, err := c.Output()
		if c.ProcessState == nil || c.ProcessState.ExitCode() != want || (want != 0 && len(data) > 0) {
			t.Fatalf("%s: want %d, got %v, output length %d", args[0], want, err, len(data))
		}
		lastAudit = log.String()
		if log.Len() == 0 {
			t.Fatal("missing audit")
		}
		if bytes.Contains(log.Bytes(), []byte(hex.EncodeToString(pub))) || bytes.Contains(log.Bytes(), []byte(hex.EncodeToString(secret))) {
			t.Fatal("unexpected key material in diagnostics")
		}
		return data
	}
	now := time.Now().UTC()
	b := call(0, ssh.MarshalAuthorizedKey(key), "enroll", "--not-before", now.Add(-time.Minute).Format(time.RFC3339), "--not-after", now.Add(time.Hour).Format(time.RFC3339), "--trust-sha256", pin)
	policy := filepath.Join(dir, "policy.json")
	must(t, os.WriteFile(policy, b, 0600))
	issuer := hex.EncodeToString(pub)
	args := func(mode string, more ...string) []string {
		base := []string{mode, "--root", root, "--candidate", candidateDir, "--archive", archive, "--trust", registry, "--policy", policy, "--policy-sha256", digest(b), "--issuer-key", issuer, "--trust-sha256", pin}
		return append(base, more...)
	}
	call(0, nil, args("check")...)
	call(2, nil, args("sign")...)
	for _, mode := range []string{"check", "sign", "verify"} {
		for _, flag := range []string{"--issuer-key", "--trust-sha256"} {
			wrong := args(mode)
			if mode == "sign" {
				wrong = append(wrong, "--socket", socket)
			}
			if mode == "verify" {
				wrong = append(wrong, "--attestation", strings.Repeat("0", 128))
			}
			for i, v := range wrong {
				if v == flag {
					wrong[i+1] = strings.Repeat("0", 64)
				}
			}
			call(1, nil, wrong...)
			if !strings.Contains(lastAudit, "policy_binding_mismatch") {
				t.Fatalf("%s %s wrong refusal", mode, flag)
			}
		}
	}
	if requests.Load() != 0 {
		t.Fatal("ambient agent contacted")
	}
	signed := call(0, nil, args("sign", "--socket", socket)...)
	if !strings.Contains(lastAudit, "written_to_stdout") || strings.Contains(lastAudit, strings.TrimSpace(string(signed))) {
		t.Fatal("bad delivery audit")
	}
	if len(signed) != 129 || signed[128] != '\n' {
		t.Fatal("signature shape")
	}
	sig := string(signed[:128])
	verifyArgs := func(value string) []string {
		return args("verify", "--attestation", value)
	}
	call(0, nil, verifyArgs(sig)...)
	call(1, nil, verifyArgs(strings.Repeat("0", 128))...)
	if !strings.Contains(lastAudit, "invalid_attestation") {
		t.Fatal("wrong attestation refusal")
	}
	// Exercise a closed reader on the actual process stdout.
	reader, writer, err := os.Pipe()
	must(t, err)
	must(t, reader.Close())
	var audit bytes.Buffer
	broken := exec.CommandContext(t.Context(), exe, args("sign", "--socket", socket)...)
	broken.Env = []string{}
	broken.Stdout = writer
	broken.Stderr = &audit
	err = broken.Run()
	must(t, writer.Close())
	if err == nil || broken.ProcessState == nil || broken.ProcessState.ExitCode() != 3 || !strings.Contains(audit.String(), "delivery_failed") || strings.Contains(audit.String(), `"exit":0`) || strings.Contains(audit.String(), sig) {
		t.Fatal("closed stdout must not report success or disclose signature")
	}
	// The existing candidate verifier must accept the very same five lines.
	r := execute("signatures", options{root: root, candidate: candidateDir, trust: registry, pin: pin, issuerKey: issuer, attestation: sig}, object{})
	if r.code != 0 {
		t.Fatal(r.reason)
	}
	revoked := bytes.Replace(b, []byte(`"active"`), []byte(`"revoked"`), 1)
	change := func() {
		if err := os.WriteFile(policy, revoked, 0600); err != nil {
			t.Error(err)
		}
	}
	onConnect.Store(&change)
	call(1, nil, args("sign", "--socket", socket)...)
	if !strings.Contains(lastAudit, `"agentContact":"signed"`) || !strings.Contains(lastAudit, "issuer_policy_trust_pin") || strings.Contains(lastAudit, sig) {
		t.Fatal("missing or unsafe post-sign audit")
	}
	call(1, nil, args("sign", "--socket", socket)...)
	if !strings.Contains(lastAudit, digest(b)) {
		t.Fatal("missing expected policy pin on rejection")
	}
	b = revoked
	call(1, nil, verifyArgs(sig)...)
	call(1, nil, args("sign", "--socket", socket)...)
	if requests.Load() != 3 {
		t.Fatal("unexpected agent connection")
	}
}
