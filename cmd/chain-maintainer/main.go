// Command chain-maintainer advances one approved background job through the
// authenticated workflow API. It has no direct database or broker access.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"example.com/tessora/internal/retention"
)

func readToken(path string) string {
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return ""
	}
	b, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || len(b) > 4096 {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func main() {
	var j retention.Job
	flag.StringVar(&j.Endpoint, "endpoint", "", "trusted HTTPS service origin")
	flag.StringVar(&j.Namespace, "namespace", "", "workflow namespace")
	flag.StringVar(&j.Tail, "tail", "", "completed latest run ID")
	flag.StringVar(&j.Reference, "reference", "", "approved ticket")
	flag.StringVar(&j.Target, "target", "", "initial segments target")
	flag.IntVar(&j.Revision, "revision", 0, "completed tail revision")
	flag.IntVar(&j.Keep, "keep", -1, "full predecessors to retain (required)")
	flag.IntVar(&j.Limit, "limit", 64, "generations per transaction (1-256)")
	flag.DurationVar(&j.Interval, "interval", 250*time.Millisecond, "delay between batches")
	file := flag.String("token-file", "", "owner-only operator session file")
	flag.Parse()
	token := readToken(*file)
	if token == "" || flag.NArg() != 0 {
		log.Fatal("expected a private operator session file and named flags")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := j.Run(ctx, nil, token, func(p retention.Progress) {
		fmt.Printf("phase=%s epoch=%d next=%d changed=%d\n", p.Phase, p.Epoch, p.NextGeneration, p.Changed)
	}); err != nil {
		log.Fatal(err)
	}
}
