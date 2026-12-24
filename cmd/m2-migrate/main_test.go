package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRefusalBeforeConnect(t *testing.T) {
	never := func(target, string, *bufio.Reader, io.Writer) bool { t.Fatal("unexpected operation"); return true }
	const valid = "install --disposable-loopback isolated 55432 spec"
	for _, args := range []string{"", "install isolated 55432 spec", valid + " extra",
		strings.Replace(valid, "install", "withdraw", 1), strings.Replace(valid, "isolated", "postgres", 1),
		strings.Replace(valid, "isolated", "baseline@remote", 1), strings.Replace(valid, "--disposable-loopback", "--force", 1)} {
		if run(strings.Fields(args), strings.NewReader("dummy\n"), io.Discard, never) {
			t.Fatal(args)
		}
	}
	for _, p := range []string{"0", "1023", "5432", "65536", "05432", "1234,9999", "1234 host=remote"} {
		args := strings.Fields(valid)
		args[3] = p
		if run(args, strings.NewReader("dummy\n"), io.Discard, never) {
			t.Fatal(p)
		}
	}
	for _, s := range []string{"", "\n", "dummy", "a\x00b\n", "dummy\r\n", strings.Repeat("x", 1024) + "\n"} {
		if run(strings.Fields(valid), strings.NewReader(s), io.Discard, never) {
			t.Fatal("invalid password accepted")
		}
	}
}

func TestFixedConnection(t *testing.T) {
	// Isolate the process environment exactly as in main, without dialing.
	if os.Getenv("M2_CONFIG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestFixedConnection$")
		cmd.Env = []string{"M2_CONFIG_CHILD=1", "PGHOST=remote", "PGOPTIONS=-c role=postgres", "PGSERVICE=untrusted"}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	os.Clearenv()
	for _, action := range []string{"install", "upgrade", "rehearse"} {
		for _, db := range []string{"isolated", "baseline"} {
			const secret = "dummy@host=remote?user=postgres"
			var out bytes.Buffer
			ok := run([]string{action, "--disposable-loopback", db, "55432", "spec"}, strings.NewReader(secret+"\n"), &out, func(v target, p string, _ *bufio.Reader, _ io.Writer) bool {
				c, err := config(v, p)
				return err == nil && v.action == action && v.root == "spec" && c.Host == "127.0.0.1" && c.Port == 55432 && c.User == "installer" && c.Database == db && c.Password == secret && len(c.Fallbacks) == 0 && c.RuntimeParams["options"] == "" && !strings.Contains(c.ConnString(), secret)
			})
			if !ok || out.Len() != 0 {
				t.Fatal("unsafe configuration or output")
			}
		}
	}
}

func TestRehearsalSequence(t *testing.T) {
	for _, tc := range []struct {
		input        string
		down, up, ok bool
		calls        string
	}{
		{"", true, true, false, ""}, {"OFFLINE", true, true, false, ""}, {"yes\n", true, true, false, ""},
		{"OFFLINE\n", false, true, false, "D"}, {"OFFLINE\n", true, false, false, "DU"}, {"OFFLINE\n", true, true, true, "DU"},
	} {
		calls := ""
		ok := rehearse(bufio.NewReader(strings.NewReader(tc.input)), io.Discard, func() bool { calls += "D"; return tc.down }, func() bool { calls += "U"; return tc.up })
		if ok != tc.ok || calls != tc.calls {
			t.Fatal(tc, calls)
		}
	}
}
