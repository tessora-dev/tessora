package m2

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Only TestProfile can provision the disposable owner. Build the tool here
// so credentials cannot be forwarded to a caller-selected executable.
func (l *lab) migrateCLI(action, database string) {
	t := l.t
	t.Helper()
	ctx, cancel := context.WithTimeout(l.ctx, 90*time.Second)
	defer cancel()
	if l.cli == "" {
		l.cli = filepath.Join(t.TempDir(), "m2-migrate")
		build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", l.cli, "../../cmd/m2-migrate")
		build.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local", "M2_TEST_ADMIN=")
		check(t, build.Run())
	}
	cmd := exec.CommandContext(ctx, l.cli, action, "--disposable-loopback", database, strconv.Itoa(int(l.cfg.Port)), os.Getenv("TESSORA_VERIFY_ROOT"))
	cmd.Env = []string{}
	in, err := cmd.StdinPipe()
	check(t, err)
	out, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = cmd.Wait()
		}
	}()
	_, err = fmt.Fprintln(in, l.pw["installer"])
	check(t, err)
	line := bufio.NewScanner(out)
	if action == "rehearse" {
		if database != "isolated" || !line.Scan() || line.Text() != "Owner connected. Fence and drain target, then send OFFLINE." {
			t.Fatal("rehearsal not ready")
		}
		_, err = l.admin.Exec(ctx, "alter database isolated allow_connections false")
		check(t, err)
		_, err = fmt.Fprintln(in, "OFFLINE")
		check(t, err)
	}
	check(t, in.Close())
	if !line.Scan() || line.Text() != "M2/060+001 migration complete" {
		t.Fatalf("CLI %s incomplete", action)
	}
	err = cmd.Wait()
	waited = true
	check(t, err)
	if action == "rehearse" {
		_, err = l.admin.Exec(ctx, "alter database isolated allow_connections true")
		check(t, err)
	}
	t.Log("F7 CLI", action, database, "complete")
}
