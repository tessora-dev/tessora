// Command fixture holds the parts of the deployed end-to-end test that are
// not Tessora itself: a Pack publisher, a Pack worker, an OIDC issuer, the
// two clients, one a workload and one a pair of operators, and an outside
// system that answers a wait.
// tests/staging/deployed.py runs it. Nothing here ships in a release image.
package main

import (
	"fmt"
	"os"

	"example.com/tessora/internal/workload"
	"example.com/tessora/sdk/go/pack"
)

const (
	uses      = "inspection.check@1.0.0"
	developer = "inspection"
)

// One task, the same in the release, the worker and the workflow.
var task = pack.Task{Uses: uses, Effect: "pure", Inputs: pack.Ports{"asset": "string", "defect": "boolean"}, Outputs: pack.Ports{"asset": "string", "hold": "boolean"}}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintln(os.Stderr, what+":", err)
		os.Exit(1)
	}
}

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "ready", "live":
		if !workload.Probe(os.Args[1]) {
			os.Exit(1)
		}
	case "release":
		release(os.Args[2:])
	case "streams":
		streams(os.Args[2:])
	case "issuer":
		issuer()
	case "worker":
		worker()
	case "flow":
		flow(os.Args[2:])
	case "review":
		review(os.Args[2:])
	case "wait":
		wait(os.Args[2:])
	case "reply":
		reply(os.Args[2:])
	case "human":
		human(os.Args[2:])
	case "close":
		closeAlone(os.Args[2:])
	case "runtimes":
		runtimes(os.Args[2:])
	default:
		os.Exit(2)
	}
}
