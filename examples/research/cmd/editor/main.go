// Command editor runs the read-only-fixture authoring example on loopback.
package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"example.com/tessora/examples/research"
	"example.com/tessora/internal/dataflow"
	"example.com/tessora/internal/floweditor"
	"example.com/tessora/internal/verify"
)

func main() {
	f, e := verify.ProfileFiles(os.Getenv("TESSORA_VERIFY_ROOT"))
	if e != nil {
		log.Fatal(e)
	}
	p, e := research.Load(f)
	if e != nil {
		log.Fatal(e)
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		log.Fatal(e)
	}
	log.Printf("Open http://%s", l.Addr())
	srv := http.Server{Handler: floweditor.Handler(dataflow.Profile{FlowSchema: p.Schema, LayoutSchema: p.Layout, Resolve: p.Resolve}, p.Source), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	log.Fatal(srv.Serve(l))
}
