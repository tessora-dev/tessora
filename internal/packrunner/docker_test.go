package packrunner

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"example.com/tessora/sdk/go/pack"
)

func TestOutputBoundary(t *testing.T) {
	ports := pack.Ports{"value": "boolean"}
	for _, bad := range []string{`{"value":true,"value":false}`, `{"value":true}{}`, `{"value":[]}`, `{"value":true,"actor":"admin"}`, `{"value":null}`, strings.Repeat("[", 65000), strings.Repeat(" ", limit) + `{"value":true}`} {
		if _, err := decode([]byte(bad), ports); err == nil {
			t.Fatal("accepted malformed output")
		}
	}
}

func TestContainer(t *testing.T) {
	image := os.Getenv("TESSORA_TEST_IMAGE")
	if image == "" {
		t.Skip("tests/signed-pack.sh requires Docker")
	}
	task := pack.Task{Uses: "inspection.check@1.0.0", Effect: "pure", Inputs: pack.Ports{"asset": "string", "defect": "boolean"}, Outputs: pack.Ports{"asset": "string", "hold": "boolean"}}
	bundle := pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: "inspection", Title: "Inspection", Version: "1.0.0"}, Tasks: []pack.Task{task}}}}
	raw, err := bundle.Encode()
	if err != nil {
		t.Fatal(err)
	}
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := pack.Release{API: pack.ReleaseVersion, Tenant: "a", Namespace: "lab", BundleSHA256: pack.Pin(raw), Publisher: pack.Pin(pk), NotBefore: time.Now().Unix() - 5, Expires: time.Now().Unix() + 90, Images: map[string]string{task.Uses: image}}
	msg, _ := r.Message()
	receipt, _ := (pack.Envelope{Release: r, Signature: hex.EncodeToString(ed25519.Sign(sk, msg))}).Encode()
	v, err := pack.VerifyRelease(raw, receipt, r.BundleSHA256, hex.EncodeToString(pk), "a", "lab", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fn, err := Handler(v, task.Uses, func(context.Context) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	var probes atomic.Int32
	fenced, e := Handler(v, task.Uses, func(context.Context) bool { return probes.Add(1) == 1 })
	if e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	if out, e := fenced(t.Context(), map[string]any{"asset": "slow", "defect": true}); e == nil || out != nil || probes.Load() < 2 || time.Since(start) > 10*time.Second {
		t.Fatal("loss of authority did not interrupt task")
	}
	for _, asset := range []string{"ok", "overflow", "exit", "slow"} {
		ctx, stop := context.WithTimeout(t.Context(), 12*time.Second)
		if asset == "slow" {
			stop()
			ctx, stop = context.WithTimeout(t.Context(), 2*time.Second)
		}
		out, err := fn(ctx, map[string]any{"asset": asset, "defect": true})
		stop()
		if asset == "ok" && (err != nil || out["hold"] != true) || asset != "ok" && (err == nil || out != nil) {
			t.Fatal(asset, err)
		}
	}
}

// Run the real container launcher in a subprocess, kill it after Docker
// independently reports the task running, and sweep only this test's ID.
func TestOrphan(t *testing.T)         { orphan(t, false) }
func TestWatcherRestart(t *testing.T) { orphan(t, true) }
func orphan(t *testing.T, supervised bool) {
	image := os.Getenv("TESSORA_TEST_IMAGE")
	if image == "" {
		t.Skip("tests/signed-pack.sh requires Docker")
	}
	if end := os.Getenv("TESSORA_ORPHAN_HELPER"); end != "" {
		deadline, e := strconv.ParseInt(end, 10, 64)
		if e != nil {
			t.Fatal(e)
		}
		run(t.Context(), image, deadline, []byte(`{"asset":"slow","defect":true}`), pack.Ports{"asset": "string", "hold": "boolean"})
		t.Fatal("unexpected task exit")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	end := time.Now().Unix() + 6
	if supervised {
		end += 4
	}
	label := group + "=" + strconv.FormatInt(end, 10)
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOrphan$")
	child.Env = []string{"PATH=" + os.Getenv("PATH"), "TESSORA_TEST_IMAGE=" + image, "TESSORA_ORPHAN_HELPER=" + strconv.FormatInt(end, 10)}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			child.Process.Kill()
			child.Wait()
		}
	}()
	var id string
	for time.Now().Unix() < end {
		out, e := docker(ctx, nil, "ps", "-q", "--no-trunc", "--filter", "label="+label, "--filter", "ancestor="+image)
		if e != nil {
			t.Fatal(e)
		}
		id = strings.TrimSpace(string(out))
		if idPattern.MatchString(id) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !idPattern.MatchString(id) {
		t.Fatal("no running fixture")
	}
	defer remove(id)
	if e := child.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	if child.Wait() == nil {
		t.Fatal("helper survived")
	}
	state := func() string {
		raw, e := docker(ctx, nil, "ps", "-a", "--filter", "id="+id, "--format", "{{.State}}")
		if e != nil {
			t.Fatal(e)
		}
		return strings.TrimSpace(string(raw))
	}
	if state() != "running" {
		t.Fatal("missing orphan")
	}
	if e := reap(ctx, id); e != nil || state() != "running" {
		t.Fatal("premature removal", e)
	}
	if supervised {
		watcher := exec.CommandContext(ctx, os.Getenv("TESSORA_TEST_GATEWAY"), "supervise-watch", id)
		watcher.Env = []string{"PATH=" + os.Getenv("PATH")}
		stdout, e := watcher.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		if e = watcher.Start(); e != nil {
			t.Fatal(e)
		}
		defer func() {
			if err := watcher.Process.Signal(syscall.SIGTERM); err != nil {
				t.Error(err)
			}
			if err := watcher.Wait(); err != nil {
				t.Errorf("unclean supervisor shutdown: %v", err)
			}
		}()
		scan := bufio.NewScanner(stdout)
		observed := func() int {
			var pid int
			if !scan.Scan() {
				t.Fatal("no successful cleanup sweep")
			}
			if _, e := fmt.Sscanf(scan.Text(), "watching %d", &pid); e != nil || pid <= 1 {
				t.Fatal("missing watcher identity")
			}
			return pid
		}
		first := observed()
		proc, e := os.FindProcess(first)
		if e != nil {
			t.Fatal(e)
		}
		if e = proc.Kill(); e != nil {
			t.Fatal(e)
		}
		if next := observed(); next == first || time.Now().Unix() >= end || state() != "running" {
			t.Fatal("no live replacement watcher before deadline")
		}
		for state() != "" {
			if ctx.Err() != nil {
				t.Fatal("cleanup missed deadline")
			}
			time.Sleep(200 * time.Millisecond)
		}
		if time.Now().Unix() < end {
			t.Fatal("premature cleanup")
		}
		return
	}
	time.Sleep(time.Until(time.Unix(end, 0)))
	if e := reap(ctx, id); e != nil || state() != "" {
		t.Fatal("orphan remains", e)
	}
}
