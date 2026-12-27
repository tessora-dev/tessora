// Package packrunner is the trusted, host-side boundary for pure pack tasks.
// The container only receives task input over stdin. No worker session,
// Docker client, or broker connection is mounted into the task.
package packrunner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"example.com/tessora/sdk/go/pack"
)

const limit = 65536
const group = "io.tessora.pure.v1"

var failed = errors.New("isolated task unavailable")
var idPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type capped struct {
	buf  bytes.Buffer
	stop context.CancelFunc
}

func (w *capped) Write(b []byte) (int, error) {
	if w.buf.Len()+len(b) > limit {
		w.stop()
		return 0, failed
	}
	return w.buf.Write(b)
}

// Local daemon only. Use an empty Docker configuration to exclude ambient
// proxy injection. Never include command output or task data in errors.
func docker(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, cleanup, e := client(ctx, args...)
	if e != nil {
		return nil, e
	}
	defer cleanup()
	c.Stdin = bytes.NewReader(input)
	out := &capped{stop: cancel}
	c.Stdout = out
	c.Stderr = &capped{stop: cancel}
	c.WaitDelay = time.Second
	if c.Run() != nil || ctx.Err() != nil {
		return nil, failed
	}
	return out.buf.Bytes(), nil
}

func decode(data []byte, ports pack.Ports) (map[string]any, error) {
	if len(data) > limit || !utf8.Valid(data) {
		return nil, failed
	}
	d := json.NewDecoder(bytes.NewReader(data))
	first, e := d.Token()
	if e != nil || first != json.Delim('{') {
		return nil, failed
	}
	out := map[string]any{}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok || ports[name] == "" {
			return nil, failed
		}
		if _, dup := out[name]; dup {
			return nil, failed
		}
		v, e := d.Token()
		if e != nil {
			return nil, failed
		}
		switch x := v.(type) {
		case bool:
			if ports[name] != "boolean" {
				return nil, failed
			}
		case string:
			if ports[name] != "string" || x == "" || strings.ContainsRune(x, 0) {
				return nil, failed
			}
		default:
			return nil, failed
		}
		out[name] = v
	}
	if last, e := d.Token(); e != nil || last != json.Delim('}') || len(out) != len(ports) {
		return nil, failed
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, failed
	}
	return out, nil
}

func remove(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, e := docker(ctx, nil, "rm", "-f", "-v", id)
	return e
}

// Reap is also available as a standalone, operator-scheduled command on
// a dedicated daemon. It covers uncatchable gateway exits after create.
func Reap(ctx context.Context) error { return reap(ctx, "") }

// ReapOne limits the maintenance operation to one complete container ID.
func ReapOne(ctx context.Context, id string) error {
	if !ValidContainer(id) {
		return failed
	}
	return reap(ctx, id)
}

func ValidContainer(id string) bool { return idPattern.MatchString(id) }

func reap(ctx context.Context, only string) error {
	args := []string{"ps", "-a", "--no-trunc", "--filter", "label=" + group, "--filter", "name=tessora-pure-", "--format", "{{.ID}} {{.Names}} {{.Label \"" + group + "\"}}"}
	if only != "" {
		args = append(args, "--filter", "id="+only)
	}
	c, cleanup, e := client(ctx, args...)
	if e != nil {
		return failed
	}
	defer cleanup()
	stream, e := c.StdoutPipe()
	if e != nil || c.Start() != nil {
		return failed
	}
	var result error
	scan := bufio.NewScanner(stream)
	for scan.Scan() {
		f := strings.Fields(scan.Text())
		if len(f) != 3 || !idPattern.MatchString(f[0]) || !strings.HasPrefix(f[1], "tessora-pure-") {
			continue
		}
		end, err := strconv.ParseInt(f[2], 10, 64)
		if err == nil && end > 0 && end <= time.Now().Unix() {
			if remove(f[0]) != nil {
				result = failed
			}
		}
	}
	if scan.Err() != nil {
		stream.Close()
		result = failed
	}
	if c.Wait() != nil {
		result = failed
	}
	return result
}

func client(ctx context.Context, args ...string) (*exec.Cmd, func(), error) {
	dir, e := os.MkdirTemp("", "tessora-docker-")
	if e != nil {
		return nil, nil, failed
	}
	c := exec.CommandContext(ctx, "docker", append([]string{"--config", dir, "--host=unix:///var/run/docker.sock"}, args...)...)
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	c.WaitDelay = time.Second
	return c, func() { os.RemoveAll(dir) }, nil
}

func Handler(v pack.Verified, uses string, ready func(context.Context) bool) (func(context.Context, map[string]any) (map[string]any, error), error) {
	task, image, _, e := v.Binding(uses)
	if e != nil || ready == nil {
		return nil, failed
	}
	permit := v.Permit()
	return func(ctx context.Context, input map[string]any) (map[string]any, error) {
		if time.Now().Unix() < permit.NotBefore {
			return nil, failed
		}
		deadline := min(time.Now().Unix()+20, permit.Expires)
		ctx, cancel := context.WithDeadline(ctx, time.Unix(deadline, 0))
		defer cancel()
		raw, e := json.Marshal(input)
		if e != nil || len(raw) > limit || ctx.Err() != nil {
			return nil, failed
		}
		if _, e = decode(raw, task.Inputs); e != nil {
			return nil, failed
		}
		probe := func() bool {
			p, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			return ready(p) && p.Err() == nil
		}
		if !probe() {
			return nil, failed
		}
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if !probe() {
						cancel()
						return
					}
				}
			}
		}()
		return run(ctx, image, deadline, raw, task.Outputs)
	}, nil
}
func run(ctx context.Context, image string, deadline int64, input []byte, ports pack.Ports) (out map[string]any, err error) {
	info, e := docker(ctx, nil, "info", "--format", "{{json .SecurityOptions}}")
	if e != nil || !bytes.Contains(info, []byte("name=seccomp,profile=builtin")) {
		return nil, failed
	}
	meta, e := docker(ctx, nil, "image", "inspect", "--format", "{{.Id}} {{.Os}} {{.Architecture}} {{if index .Config \"Volumes\"}}1{{else}}0{{end}}", image)
	if e != nil || strings.TrimSpace(string(meta)) != image+" linux "+runtime.GOARCH+" 0" {
		return nil, failed
	}
	name := "tessora-pure-" + strings.ToLower(rand.Text())
	cid, e := docker(ctx, nil, "create", "--pull=never", "--name", name, "-i", "--network=none", "--read-only", "--cap-drop=ALL", "--user=65534:65534", "--security-opt=no-new-privileges:true", "--pids-limit=32", "--cpus=0.5", "--memory=64m", "--memory-swap=64m", "--ulimit=core=0:0", "--ipc=none", "--no-healthcheck", "--log-driver=none", "--restart=no", "--workdir=/", "--entrypoint=/task", "--label", group+"="+strconv.FormatInt(deadline, 10), image)
	id := strings.TrimSpace(string(cid))
	if e != nil || !idPattern.MatchString(id) {
		return nil, failed
	}
	defer func() {
		if remove(id) != nil {
			out = nil
			err = failed
		}
	}()
	check, e := docker(ctx, nil, "inspect", "--format", "{{.Image}} {{len .Mounts}} {{.HostConfig.NetworkMode}} {{.HostConfig.ReadonlyRootfs}} {{.Config.User}}", id)
	if e != nil || strings.TrimSpace(string(check)) != image+" 0 none true 65534:65534" {
		return nil, failed
	}
	data, e := docker(ctx, input, "start", "-a", "-i", id)
	if e != nil {
		return nil, failed
	}
	status, e := docker(ctx, nil, "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}} {{.State.OOMKilled}}", id)
	if e != nil || strings.TrimSpace(string(status)) != "exited 0 false" {
		return nil, failed
	}
	return decode(data, ports)
}
