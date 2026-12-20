// Package native contains Runtime-side clients. Only local invocation fields
// cross the private handler socket. No broker or service keys are forwarded.
package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	wire "example.com/tessora/internal/native"
	"example.com/tessora/sdk/go/native/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Object = wire.Object
type Local struct {
	contracts wire.Contracts
	http      *http.Client
	conn      *grpc.ClientConn
	rpc       pb.WorkerClient
	instance  string
}

func Open(ctx context.Context, m wire.Contracts, profile, path, instance string) (*Local, error) {
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !filepath.IsAbs(path) || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 || instance == "" {
		return nil, wire.Denied
	}
	socket, e := os.Lstat(path)
	if e != nil || socket.Mode()&os.ModeSocket == 0 {
		return nil, wire.Denied
	}
	dial := func(ctx context.Context, _ string) (net.Conn, error) {
		cur, e := os.Lstat(path)
		if e != nil || !os.SameFile(socket, cur) {
			return nil, wire.Denied
		}
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}
	l := &Local{contracts: m, instance: instance}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	switch profile {
	case "http_v1":
		l.http = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, a string) (net.Conn, error) { return dial(ctx, a) }}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		h, e := l.request(ctx, "GET", "/v1/health", nil)
		if e != nil || len(h) != 2 || h["instance"] != instance || h["ready"] != true {
			l.Close()
			return nil, wire.Denied
		}
	case "grpc_v1":
		l.conn, e = grpc.NewClient("passthrough:///handler", grpc.WithContextDialer(dial), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if e != nil {
			return nil, e
		}
		l.rpc = pb.NewWorkerClient(l.conn)
		h, e := l.rpc.Health(ctx, &pb.Empty{})
		if e != nil || !h.Ready || h.Instance != instance {
			l.Close()
			return nil, wire.Denied
		}
	default:
		return nil, wire.Denied
	}
	return l, nil
}
func (l *Local) Close() {
	if l.http != nil {
		l.http.CloseIdleConnections()
	}
	if l.conn != nil {
		l.conn.Close()
	}
}
func (l *Local) request(ctx context.Context, method, path string, data []byte) (Object, error) {
	r, e := http.NewRequestWithContext(ctx, method, "http://handler"+path, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	if data != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, e := l.http.Do(r)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("local HTTP %d", resp.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 262145))
	var o Object
	if e != nil || len(raw) > 262144 || json.Unmarshal(raw, &o) != nil {
		return nil, wire.Denied
	}
	return o, nil
}

// Execute uses the original validated invocation for all three operations.
func (l *Local) Execute(ctx context.Context, op string, v Object) (Object, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, e := wire.Canonical(v)
	if e != nil {
		return nil, e
	}
	v, e = l.contracts.Decode("local-invocation", raw)
	if e != nil {
		return nil, e
	}
	k := &pb.Key{Invocation: v["invocation"].(string), Epoch: uint64(v["epoch"].(float64))}
	method := map[string]string{"invoke": "POST", "inspect": "GET", "cancel": "DELETE"}[op]
	if method == "" {
		return nil, errors.New("unknown local operation")
	}
	var out Object
	if l.http != nil {
		path := "/v1/invocations"
		if op != "invoke" {
			path += "/" + k.Invocation + "?epoch=" + strconv.FormatUint(k.Epoch, 10)
			raw = nil
		}
		out, e = l.request(ctx, method, path, raw)
	} else {
		var r *pb.Status
		switch op {
		case "invoke":
			input, _ := wire.Canonical(v["input"])
			r, e = l.rpc.Invoke(ctx, &pb.Invocation{Key: k, Handler: v["handler"].(string), Deadline: v["deadline"].(string), Traceparent: v["traceparent"].(string), InputJcs: input})
		case "inspect":
			r, e = l.rpc.Inspect(ctx, k)
		case "cancel":
			r, e = l.rpc.Cancel(ctx, k)
		}
		if e != nil {
			return nil, e
		}
		if r.Key == nil || len(r.ProtoReflect().GetUnknown()) != 0 {
			return nil, wire.Denied
		}
		out = Object{"invocation": r.Key.Invocation, "epoch": float64(r.Key.Epoch)}
		switch d := r.Disposition.(type) {
		case *pb.Status_RunningProgress:
			out["state"] = "RUNNING"
			out["progress"] = float64(d.RunningProgress)
		case *pb.Status_Cancelled:
			if !d.Cancelled {
				return nil, wire.Denied
			}
			out["state"] = "CANCELLED"
		case *pb.Status_FailedErrorCode:
			out["state"] = "FAILED"
			out["errorCode"] = d.FailedErrorCode
		case *pb.Status_SucceededOutputJcs:
			var o Object
			if json.Unmarshal(d.SucceededOutputJcs, &o) != nil {
				return nil, wire.Denied
			}
			c, _ := wire.Canonical(o)
			if !bytes.Equal(c, d.SucceededOutputJcs) {
				return nil, wire.Denied
			}
			out["state"] = "SUCCEEDED"
			out["output"] = o
		default:
			return nil, wire.Denied
		}
	}
	if e != nil {
		return nil, e
	}
	if out["invocation"] != v["invocation"] || out["epoch"] != v["epoch"] || l.contracts["local-status"].Validate(out) != nil {
		return nil, wire.Denied
	}
	return out, nil
}
