// Command demo exercises the loopback M1 HTTP contract inside Compose.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"example.com/tessora/internal/compiler"
)

type object = map[string]any

func api(path, key string, body any, dst any) {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	data, err := json.Marshal(body)
	if err != nil {
		log.Fatal(err)
	}
	req, err := http.NewRequest(method, "http://127.0.0.1:8080/v1/namespaces/lab/"+path, bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	token, err := os.ReadFile("/server/user")
	if err != nil {
		log.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 5 * time.Second}
	res, err := client.Do(req)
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
	plan, err := compiler.Compile(src)
	if err != nil {
		log.Fatal(err)
	}
	var release, run struct{ ID string }
	api("releases", plan.Digest(), object{"graph": json.RawMessage(plan.Graph()), "lockDigest": plan.LockDigest()}, &release)
	key := "lab-run-1"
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
