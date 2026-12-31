package sdk

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
)

type inputReaderKey struct{}
type inputReader func(context.Context, string) ([]byte, error)

var errRead = errors.New("workflow input unavailable")

// ReadInput is available to a Go task only during its active lease.
// The host resolves the named port. The worker never supplies a storage path.
func ReadInput(ctx context.Context, port string) ([]byte, error) {
	read, ok := ctx.Value(inputReaderKey{}).(inputReader)
	if !ok {
		return nil, errRead
	}
	return read(ctx, port)
}

// fetch reads the object of one port through the Runtime, which asks the
// Controller over NATS. The worker makes no HTTP call.
func inputContext(ctx context.Context, input Object, fetch inputReader) context.Context {
	// Capture only the expected immutable descriptors before calling user code.
	expected := map[string]string{}
	for k, v := range input {
		if m, ok := v.(Object); ok {
			if digest, ok := m["sha256"].(string); ok {
				expected[k] = digest
			}
		}
	}
	if len(expected) == 0 {
		return ctx
	}
	read := func(call context.Context, port string) ([]byte, error) {
		if len(expected[port]) != 64 || ctx.Err() != nil {
			return nil, errRead
		}
		call, cancel := context.WithTimeout(call, 10*time.Second)
		defer cancel()
		b, e := fetch(call, port)
		if e != nil || len(b) > 1<<20 || ctx.Err() != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != expected[port] {
			return nil, errRead
		}
		return b, nil
	}
	return context.WithValue(ctx, inputReaderKey{}, inputReader(read))
}
