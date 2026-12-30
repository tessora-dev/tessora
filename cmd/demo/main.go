// Command demo exercises M1 over Compose loopback or the staging canary identity.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/workload"
)

type object = map[string]any

type endpoint struct {
	url, token string
	client     http.Client
}

// A failover can interrupt a history read. Never retry a mutation or
// an authorization failure. Bound recovery by both attempts and elapsed time.
func (e endpoint) do(req *http.Request) (*http.Response, error) {
	if e.token != "" || req.Method != http.MethodGet {
		return e.client.Do(req)
	}
	ctx := req.Context()
	for attempt := 0; ; attempt++ {
		res, err := e.client.Do(req)
		if err == nil && res.StatusCode != 502 && res.StatusCode != 503 && res.StatusCode != 504 {
			return res, nil
		}
		if attempt >= 44 {
			return res, err
		}
		if res != nil {
			res.Body.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (e endpoint) api(path, key string, body any, dst any) {
	var data []byte
	method := "GET"
	if body != nil {
		method = "POST"
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			log.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, e.url+path, bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	res, err := e.do(req)
	if err != nil {
		log.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		log.Fatal(res.Status)
	}
	if err = json.NewDecoder(res.Body).Decode(dst); err != nil {
		log.Fatal(err)
	}
}

func main() {
	src, err := os.ReadFile("/fork.yaml")
	if err != nil {
		log.Fatal(err)
	}
	key := "lab-run-1"
	target := endpoint{client: http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if len(os.Args) == 2 && os.Args[1] == "canary" {
		scope, err := workload.FromEnv()
		if err != nil {
			log.Fatal("missing cell scope")
		}
		cfg, err := scope.Identity("canary")
		if err != nil {
			log.Fatal("missing canary credential")
		}
		target.url = workload.API + "/v1/namespaces/" + scope.Namespace + "/"
		target.client.Transport = &http.Transport{TLSClientConfig: cfg}
		// A new pod may start before its service routing has converged.
		// Prove connectivity with a read before issuing the first mutation.
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		probe, err := http.NewRequestWithContext(ctx, http.MethodGet, workload.API+"/worker-ready", nil)
		if err != nil {
			cancel()
			log.Fatal("canary readiness request failed")
		}
		res, err := target.do(probe)
		if err != nil {
			cancel()
			log.Fatal("canary readiness unavailable")
		}
		res.Body.Close()
		cancel()
		if res.StatusCode != 200 {
			log.Fatal("canary readiness: ", res.Status)
		}
		src = bytes.Replace(src, []byte("namespace: lab"), []byte("namespace: "+scope.Namespace), 1)
		key = rand.Text()
	} else {
		if len(os.Args) != 1 {
			os.Exit(2)
		}
		token, err := os.ReadFile("/server/user")
		if err != nil {
			log.Fatal("missing lab session")
		}
		target.token = string(token)
		target.url = "http://127.0.0.1:8080/v1/namespaces/lab/"
	}
	api := target.api
	plan, err := compiler.Compile(src)
	if err != nil {
		log.Fatal(err)
	}
	var release, run struct{ ID string }
	api("releases", plan.Digest(), object{"graph": json.RawMessage(plan.Graph()), "lockDigest": plan.LockDigest()}, &release)
	api("executions", key, object{"releaseId": release.ID, "businessKey": key, "input": object{"text": "hello"}}, &run)
	fmt.Println("execution", run.ID)
	for range 100 {
		var events []struct {
			Type string
			Data object
		}
		api("executions/"+run.ID+"/events", "", nil, &events)
		counts := map[string]int{}
		workers := map[string]bool{}
		var output any
		for _, e := range events {
			counts[e.Type]++
			switch e.Type {
			case "TASK_CLAIMED":
				workers[e.Data["workerId"].(string)] = true
			case "RUN_COMPLETED":
				output = e.Data["output"]
			case "INCIDENT_OPENED":
				log.Fatal("incident")
			}
		}
		if output != nil {
			raw, _ := json.Marshal(output)
			fmt.Println(string(raw), counts, workers)
			attempts := 2
			if os.Getenv("M1_FAILURES") == "1" {
				attempts = 3
			}
			if string(raw) != `{"length":5,"text":"hello"}` || counts["TASK_CLAIMED"] != attempts || counts["TASK_EXPIRED"] != attempts-2 || counts["TASK_SUCCEEDED"] != 2 || counts["JOIN_RELEASED"] != 1 || counts["RUN_COMPLETED"] != 1 || len(workers) != 2 {
				log.Fatal("unexpected M1 history")
			}
			return
		}
		time.Sleep(time.Second)
	}
	log.Fatal("completion timeout")
}
