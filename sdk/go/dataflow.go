package sdk

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"example.com/tessora/internal/runtime"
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

func (w Worker) inputContext(ctx context.Context, task string, input Object, l runtime.Held) context.Context {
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
		call, cancel := context.WithTimeout(call, 5*time.Second)
		defer cancel()
		endpoint := w.API + "/v1/namespaces/" + url.PathEscape(w.Namespace) + "/tasks/" + url.PathEscape(task) + "/inputs/" + url.PathEscape(port)
		req, e := http.NewRequestWithContext(call, http.MethodGet, endpoint, nil)
		if e != nil {
			return nil, errRead
		}
		req.Header.Set("Authorization", "Bearer "+w.Session)
		req.Header.Set("Tessora-Attempt", l.AttemptID)
		req.Header.Set("Tessora-Epoch", strconv.Itoa(l.Epoch))
		client := http.DefaultClient
		if w.Client != nil {
			client = w.Client
		}
		local := *client
		local.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		res, e := local.Do(req)
		if e != nil {
			return nil, errRead
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return nil, errRead
		}
		b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
		if e != nil || len(b) > 1<<20 || ctx.Err() != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != expected[port] {
			return nil, errRead
		}
		return b, nil
	}
	return context.WithValue(ctx, inputReaderKey{}, inputReader(read))
}
