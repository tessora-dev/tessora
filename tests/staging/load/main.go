// Command load submits one-shot starts from the staging canary identity.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"example.com/tessora/internal/workload"
)

func start(client *http.Client, namespace, release, key string) (int, string) {
	body, err := json.Marshal(map[string]any{"releaseId": release, "businessKey": key, "input": map[string]string{"text": "hello"}})
	if err != nil {
		log.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, workload.API+"/v1/namespaces/"+namespace+"/executions", bytes.NewReader(body))
	if err != nil {
		log.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.GetBody = nil // Never replay an ambiguous POST.
	res, err := client.Do(req)
	if err != nil {
		return 0, "-"
	}
	defer res.Body.Close()
	var run struct{ ID string }
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if json.NewDecoder(res.Body).Decode(&run) != nil || run.ID == "" {
			log.Fatal("invalid success response")
		}
		return res.StatusCode, run.ID
	}
	return res.StatusCode, "-"
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("expected release ID")
	}
	scope, err := workload.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := scope.Identity("canary")
	if err != nil {
		log.Fatal(err)
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var wg sync.WaitGroup
	t := time.Now()
	for i := range 90 {
		time.Sleep(time.Until(t.Add(time.Duration(i) * time.Second)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("lag-%03d", i)
			sent := time.Since(t).Milliseconds()
			code, id := start(client, scope.Namespace, os.Args[1], key)
			fmt.Println(key, sent, time.Since(t).Milliseconds(), code, id)
		}()
	}
	wg.Wait()
}
