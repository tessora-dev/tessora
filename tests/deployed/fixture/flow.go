package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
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

// canary is a workload of the cell with the canary identity, and the
// cell's Pack as its developer holds it.
type canary struct {
	ns     string
	client *http.Client
	pack   *domainpack.Pack
}

func enter() canary {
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
	return canary{scope.Namespace, workloadClient(cfg), p}
}

func workloadClient(cfg *tls.Config) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// request sends one call to the cell's API. A refusal is an error that
// starts with the status.
func request(client *http.Client, ns, path, key string, body, dst any) error {
	method, data := "GET", []byte(nil)
	if body != nil {
		method = "POST"
		data, _ = json.Marshal(body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, workload.API+"/v1/namespaces/"+ns+"/"+path, bytes.NewReader(data))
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

func (c canary) call(path, key string, body, dst any) error {
	return request(c.client, c.ns, path, key, body, dst)
}

// publish compiles a workflow with the Pack and publishes it. A new pod
// can start before its route to the service has converged.
func (c canary) publish(source string) string {
	plan, err := c.pack.Compile(fmt.Appendf(nil, source, c.ns))
	must(err, "workflow")
	var release struct{ ID string }
	for attempt := 0; ; attempt++ {
		err = c.call("releases", plan.Digest(), map[string]any{"graph": json.RawMessage(plan.Graph()), "lockDigest": plan.LockDigest()}, &release)
		if err == nil || attempt == 30 {
			break
		}
		time.Sleep(2 * time.Second)
	}
	must(err, "publish")
	return release.ID
}

// event is one entry of a run's history as the API returns it.
type event struct {
	Type string
	Data map[string]any
}

// flow publishes a workflow that uses the Pack's task, starts one run and
// reports how the run ended and which worker claimed the task.
func flow(args []string) {
	if len(args) != 1 {
		os.Exit(2)
	}
	c := enter()
	release := c.publish(workflow)
	// The control API has no route for a worker (ADR 007). The canary is
	// admitted, so the answer is the listener's and not a refusal.
	for _, retired := range []string{"claim", "renew"} {
		var none map[string]any
		err := c.call("tasks/"+rand.Text()+"/"+retired, rand.Text(), map[string]any{}, &none)
		if err == nil || !strings.HasPrefix(err.Error(), "404 ") {
			must(fmt.Errorf("%v", err), "a worker route answers: "+retired)
		}
	}
	var run struct{ ID string }
	key := rand.Text()
	must(c.call("executions", key, map[string]any{"releaseId": release, "businessKey": key, "input": map[string]any{"asset": args[0], "defect": true}}, &run), "start")
	for range 120 {
		var events []event
		must(c.call("executions/"+run.ID+"/events", "", nil, &events), "history")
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
