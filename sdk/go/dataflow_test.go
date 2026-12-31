package sdk

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
)

func TestDataflowIntegrity(t *testing.T) {
	calls := 0
	fetch := func(_ context.Context, port string) ([]byte, error) {
		if port != "file" {
			t.Fatal("asked for a port that has no object: ", port)
		}
		switch calls++; calls {
		case 1:
			return nil, errors.New("unavailable")
		case 2:
			return []byte("changed"), nil
		}
		return []byte("original"), nil
	}
	meta := Object{"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("original")))}
	ctx := inputContext(t.Context(), Object{"file": meta}, fetch)
	// The task cannot change what it is allowed to read.
	meta["sha256"] = fmt.Sprintf("%x", sha256.Sum256([]byte("changed")))
	for _, port := range []string{"missing", "file", "file"} {
		if b, err := ReadInput(ctx, port); err == nil || b != nil {
			t.Fatal(port, "unexpected read")
		}
	}
	if b, err := ReadInput(ctx, "file"); err != nil || string(b) != "original" || calls != 3 {
		t.Fatal("unexpected response", err)
	}
}
