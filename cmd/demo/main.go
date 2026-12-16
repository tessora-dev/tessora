// Command demo exercises M1 over Compose loopback or the staging canary identity.
package main

import (
	"bytes"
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

func (e endpoint) api(path, key string, body any, dst any) {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	data, err := json.Marshal(body)
	if err != nil {
		log.Fatal(err)
	}
	req, err := http.NewRequest(method, e.url+path, bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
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
		cfg, err := workload.Identity("canary")
		if err != nil {
			log.Fatal("missing canary credential")
		}
		target.url = workload.API + "/v1/namespaces/" + workload.Namespace + "/"
		target.client.Transport = &http.Transport{TLSClientConfig: cfg}
		src = bytes.Replace(src, []byte("namespace: lab"), []byte("namespace: "+workload.Namespace), 1)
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
