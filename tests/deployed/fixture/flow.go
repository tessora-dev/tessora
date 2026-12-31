package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/workload"
	"example.com/tessora/sdk/go/pack"
)

const workflow = `apiVersion: wf/v1
kind: Workflow
namespace: %s
name: inspection
version: 1.0.0
start: check
nodes:
- id: check
  kind: task
  uses: inspection.check@1.0.0
  bind: {asset: "$input.asset", defect: "$input.defect"}
  edges: {ok: done}
- id: done
  kind: end
  outcome: COMPLETED
  bind: {asset: "$nodes.check.output.asset", hold: "$nodes.check.output.hold"}
  edges: {}
`

// flow is a workload of the cell with the canary identity. It publishes a
// workflow that uses the Pack's task, starts one run and reports how the
// run ended and which worker claimed the task.
func flow(args []string) {
	if len(args) != 1 {
		os.Exit(2)
	}
	scope, err := workload.FromEnv()
	must(err, "cell scope")
	cfg, err := scope.Identity("canary")
	must(err, "canary identity")
	v, err := pack.LoadAttested(os.Getenv("TESSORA_PACK_FILE"), os.Getenv("TESSORA_PACK_RELEASE"), os.Getenv("TESSORA_PACK_SHA256"), os.Getenv("TESSORA_PACK_PUBLISHER"), scope.Tenant, scope.Namespace, os.Getenv("TESSORA_PACK_PROOF"), os.Getenv("TESSORA_PACK_BUILDER"), time.Now())
	must(err, "release")
	catalog, err := domainpack.FromRelease(v)
	must(err, "catalog")
	p, err := catalog.Load(os.Getenv("TESSORA_DOMAIN_PACK"))
	must(err, "edition")
	plan, err := p.Compile(fmt.Appendf(nil, workflow, scope.Namespace))
	must(err, "workflow")
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := workload.API + "/v1/namespaces/" + scope.Namespace + "/"
	call := func(path, key string, body, dst any) error {
		method, data := "GET", []byte(nil)
		if body != nil {
			method = "POST"
			data, _ = json.Marshal(body)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			detail, _ := io.ReadAll(io.LimitReader(res.Body, 512))
			return errors.New(res.Status + " " + string(detail))
		}
		return json.NewDecoder(res.Body).Decode(dst)
	}
	// A new pod can start before its route to the service has converged.
	var release, run struct{ ID string }
	for attempt := 0; ; attempt++ {
		err = call("releases", plan.Digest(), map[string]any{"graph": json.RawMessage(plan.Graph()), "lockDigest": plan.LockDigest()}, &release)
		if err == nil || attempt == 30 {
			break
		}
		time.Sleep(2 * time.Second)
	}
	must(err, "publish")
	// The control API has no route for a worker (ADR 007). The canary is
	// admitted, so the answer is the listener's and not a refusal.
	for _, retired := range []string{"claim", "renew"} {
		var none map[string]any
		err = call("tasks/"+rand.Text()+"/"+retired, rand.Text(), map[string]any{}, &none)
		if err == nil || !strings.HasPrefix(err.Error(), "404 ") {
			must(fmt.Errorf("%v", err), "a worker route answers: "+retired)
		}
	}
	key := rand.Text()
	must(call("executions", key, map[string]any{"releaseId": release.ID, "businessKey": key, "input": map[string]any{"asset": args[0], "defect": true}}, &run), "start")
	for range 120 {
		var events []struct {
			Type string
			Data map[string]any
		}
		must(call("executions/"+run.ID+"/events", "", nil, &events), "history")
		var worker any
		for _, e := range events {
			switch e.Type {
			case "TASK_CLAIMED":
				worker = e.Data["workerId"]
			case "RUN_COMPLETED":
				output, _ := json.Marshal(e.Data["output"])
				fmt.Println("execution", run.ID, "COMPLETED", worker, string(output))
				return
			case "INCIDENT_OPENED":
				fmt.Println("execution", run.ID, "INCIDENT", worker, e.Data["code"])
				return
			}
		}
		time.Sleep(time.Second)
	}
	must(errors.New("no outcome in time"), "run "+run.ID)
}
