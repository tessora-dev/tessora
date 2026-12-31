package main

import (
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

func TestInstanceName(t *testing.T) {
	for host, want := range map[string]string{
		"length-7d9f-abcde": "length-7d9f-abcde", "Worker_1.example.COM": "worker-1-example-com", "-x": "x", "": "",
		strings.Repeat("a", 80): strings.Repeat("a", 63),
	} {
		if got := instanceName(host); got != want {
			t.Fatal(host, got)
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
