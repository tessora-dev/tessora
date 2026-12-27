package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// Supervise the cleanup loop independently from session-bearing gateways.
// The service manager remains responsible for this parent process.
func supervise(ctx context.Context, args []string) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		child := exec.CommandContext(ctx, path, append([]string{"watch"}, args...)...)
		child.Env = []string{"PATH=" + os.Getenv("PATH")}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err = child.Start(); err != nil {
			return err
		}
		_ = child.Wait()
		if ctx.Err() != nil {
			return nil
		}
		fmt.Fprintln(os.Stderr, "cleanup watcher exited, restarting")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
	return nil
}
