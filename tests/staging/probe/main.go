// Command probe distinguishes a missing JetStream acknowledgement from a
// broken observation channel. It never retries a publish.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/nats-io/nats.go"
)

func main() {
	if len(os.Args) < 5 {
		log.Fatal("usage: probe URL CERTDIR (MARKER ack|blocked|unrouted | election MODE IDs...)")
	}
	mode := os.Args[3] == "election"
	if !mode && os.Args[3] != "results" && (len(os.Args) != 5 || (os.Args[4] != "ack" && os.Args[4] != "blocked" && os.Args[4] != "unrouted")) {
		log.Fatal("invalid probe arguments")
	}
	dir := os.Args[2]
	nc, err := nats.Connect(os.Args[1], nats.NoReconnect(), nats.NoEcho(), nats.RootCAs(filepath.Join(dir, "ca.crt")), nats.ClientCert(filepath.Join(dir, "bootstrap.crt"), filepath.Join(dir, "bootstrap.key")))
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	ping := func() {
		if e := nc.FlushTimeout(3 * time.Second); e != nil {
			log.Fatal(e)
		}
		if e := nc.LastError(); e != nil {
			log.Fatal(e)
		}
	}
	ping()
	if os.Args[3] == "results" {
		if err := results(nc, os.Args[4:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if mode {
		if err := election(nc, dir, os.Args[4], os.Args[5:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	msg, err := nc.Request("probe.write", []byte(os.Args[3]), 3*time.Second)
	ping()
	outcome := "blocked"
	var seq uint64
	switch {
	case errors.Is(err, nats.ErrTimeout), errors.Is(err, nats.ErrNoResponders):
		fmt.Println(os.Args[3], err)
		if os.Args[4] == "unrouted" && errors.Is(err, nats.ErrNoResponders) {
			outcome = "unrouted"
		}
	case err != nil:
		log.Fatal(err)
	default:
		var reply struct {
			Stream string
			Seq    uint64
			Error  *struct{ Code int }
		}
		if e := json.Unmarshal(msg.Data, &reply); e != nil {
			log.Fatal(e)
		}
		if reply.Error != nil && reply.Error.Code == 503 && reply.Seq == 0 {
			fmt.Println(os.Args[3], "unavailable")
		} else if reply.Error == nil && reply.Stream == "CHECK" && reply.Seq > 0 {
			outcome = "ack"
			seq = reply.Seq
		} else {
			log.Fatal("unexpected broker response")
		}
	}
	fmt.Println(os.Args[3], nc.ConnectedServerName(), outcome, seq)
	if outcome != os.Args[4] {
		log.Fatal("unexpected acknowledgement state")
	}
}
