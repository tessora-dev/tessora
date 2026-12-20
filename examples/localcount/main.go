// Command localcount is a disposable local SDK probe. The first invocation
// waits for a second key so serial execution cannot pass the concurrency test.
package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"unicode/utf8"

	wire "example.com/tessora/internal/native"
	"example.com/tessora/sdk/go/native/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type obj = map[string]any
type server struct {
	pb.UnimplementedWorkerServer
	mu     sync.Mutex
	inputs map[string]string
	counts map[string]int
	states map[string]obj
}

func (s *server) handle(id string, epoch uint64, method string, v obj) (obj, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || epoch == 0 {
		return nil, 400
	}
	k := id + "/" + strconv.FormatUint(epoch, 10)
	prev := s.states[k]
	if method == "POST" {
		if prev != nil && s.inputs[k] != wire.Digest(v) {
			return nil, 409
		}
		if prev == nil {
			input, _ := v["input"].(obj)
			text, ok := input["text"].(string)
			if !ok || v["handler"] != "count" {
				return nil, 422
			}
			s.inputs[k] = wire.Digest(v)
			s.counts[k] = utf8.RuneCountInString(text)
			prev = obj{"invocation": id, "epoch": epoch, "state": "RUNNING", "progress": 0}
			s.states[k] = prev
			if len(s.states) == 2 {
				for key, p := range s.states {
					if p["state"] == "RUNNING" {
						s.states[key] = obj{"invocation": p["invocation"], "epoch": p["epoch"], "state": "SUCCEEDED", "output": obj{"count": s.counts[key]}}
					}
				}
			}
		}
	} else if prev == nil {
		return nil, 404
	} else if method == "DELETE" && prev["state"] == "RUNNING" {
		s.states[k] = obj{"invocation": id, "epoch": epoch, "state": "CANCELLED"}
	}
	return s.states[k], 200
}
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/v1/health" {
		json.NewEncoder(w).Encode(obj{"instance": "handler", "ready": true})
		return
	}
	id := r.PathValue("id")
	epoch, _ := strconv.ParseUint(r.URL.Query().Get("epoch"), 10, 64)
	var v obj
	if r.Method == "POST" {
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 262144)).Decode(&v) != nil {
			w.WriteHeader(400)
			return
		}
		id, _ = v["invocation"].(string)
		n, _ := v["epoch"].(float64)
		epoch = uint64(n)
	}
	out, code := s.handle(id, epoch, r.Method, v)
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(out)
}
func (s *server) Health(context.Context, *pb.Empty) (*pb.HealthState, error) {
	return &pb.HealthState{Ready: true, Instance: "handler"}, nil
}
func (s *server) grpc(k *pb.Key, method string, v obj) (*pb.Status, error) {
	out, code := s.handle(k.GetInvocation(), k.GetEpoch(), method, v)
	if code != 200 {
		return nil, status.Error(map[int]codes.Code{400: codes.InvalidArgument, 404: codes.NotFound, 409: codes.FailedPrecondition, 422: codes.Unimplemented}[code], "local")
	}
	r := &pb.Status{Key: k}
	switch out["state"] {
	case "RUNNING":
		r.Disposition = &pb.Status_RunningProgress{}
	case "CANCELLED":
		r.Disposition = &pb.Status_Cancelled{Cancelled: true}
	case "SUCCEEDED":
		b, _ := wire.Canonical(out["output"])
		r.Disposition = &pb.Status_SucceededOutputJcs{SucceededOutputJcs: b}
	}
	return r, nil
}
func (s *server) Invoke(_ context.Context, v *pb.Invocation) (*pb.Status, error) {
	var input obj
	if json.Unmarshal(v.InputJcs, &input) != nil {
		return nil, status.Error(codes.InvalidArgument, "input")
	}
	return s.grpc(v.Key, "POST", obj{"handler": v.Handler, "input": input, "deadline": v.Deadline, "traceparent": v.Traceparent})
}
func (s *server) Inspect(_ context.Context, k *pb.Key) (*pb.Status, error) {
	return s.grpc(k, "GET", nil)
}
func (s *server) Cancel(_ context.Context, k *pb.Key) (*pb.Status, error) {
	return s.grpc(k, "DELETE", nil)
}
func main() {
	if len(os.Environ()) != 0 {
		panic("handler inherited environment")
	}
	l, e := net.Listen("unix", os.Args[2])
	if e != nil {
		panic(e)
	}
	s := &server{counts: map[string]int{}, inputs: map[string]string{}, states: map[string]obj{}}
	if os.Args[1] == "grpc_v1" {
		g := grpc.NewServer()
		pb.RegisterWorkerServer(g, s)
		panic(g.Serve(l))
	}
	m := http.NewServeMux()
	for _, path := range []string{"GET /v1/health", "POST /v1/invocations", "GET /v1/invocations/{id}", "DELETE /v1/invocations/{id}"} {
		m.Handle(path, s)
	}
	panic(http.Serve(l, m))
}
