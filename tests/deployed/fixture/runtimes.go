package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)

// gateway is a client of the operators' listener, once that answers.
func gateway() *http.Client {
	pem, err := os.ReadFile("/authority/ca.crt")
	must(err, "authority")
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// A new pod can start before its route to the service has converged.
	for attempt := 0; ; attempt++ {
		res, err := client.Get(operators + "/readyz")
		if err == nil {
			res.Body.Close()
			return client
		}
		if attempt == 30 {
			must(err, "operator listener")
		}
		time.Sleep(time.Second)
	}
}

// runtimes is one signed-in operator who lists the Runtimes of a pool, or
// pauses or resumes the pool, through the deployed control plane. Nothing
// here speaks to a worker: the Controller and the sidecar carry it out.
func runtimes(args []string) {
	if len(args) != 2 {
		os.Exit(2)
	}
	action, pool := args[0], args[1]
	cmd := map[string]any{"action": action, "pool": pool}
	if action != "list" {
		cmd["reason"] = "phase 2 gate"
	}
	out := signIn(gateway(), "ops", os.Getenv("TESSORA_NAMESPACE")).post("registry/runtimes", cmd, 200)
	// One word, so that the test splits the log on spaces.
	data, err := json.Marshal(out)
	must(err, "answer")
	fmt.Println("runtimes", action, string(data))
}
