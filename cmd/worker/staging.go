package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"example.com/tessora/internal/workload"
	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/cell"
)

// The built-in pools of a deployed cell. A Pack's pool runs the Pack's own
// worker program, built on the same cell package.
func staging(pool string) error {
	if pool != "echo" && pool != "length" {
		return workload.ErrIdentity
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cell.Serve(ctx, func(w sdk.Worker) (sdk.Worker, error) {
		w.Pool = pool
		return w, nil
	})
}
