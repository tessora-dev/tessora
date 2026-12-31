package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/cell"
	"example.com/tessora/sdk/go/pack"
)

// worker is the Pack author's program. It serves the release's task on the
// pool that the signed release binds, with the pod's certificate.
func worker() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	v, err := pack.LoadAttested(os.Getenv("TESSORA_PACK_FILE"), os.Getenv("TESSORA_PACK_RELEASE"), os.Getenv("TESSORA_PACK_SHA256"), os.Getenv("TESSORA_PACK_PUBLISHER"), os.Getenv("TESSORA_TENANT"), os.Getenv("TESSORA_NAMESPACE"), os.Getenv("TESSORA_PACK_PROOF"), os.Getenv("TESSORA_PACK_BUILDER"), time.Now())
	must(err, "release")
	must(cell.Serve(ctx, func(w sdk.Worker) (sdk.Worker, error) {
		return w.WithReleaseTask(v, uses, func(_ context.Context, in sdk.Object) (sdk.Object, error) {
			// The deliberate failure that opens an incident.
			if in["asset"] == "unreadable" {
				return nil, errors.New("asset tag unreadable")
			}
			return sdk.Object{"asset": in["asset"], "hold": in["defect"]}, nil
		})
	}), "worker")
}
