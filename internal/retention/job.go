// Package retention drives one explicitly authorized, resumable retention
// decision. Only the server decides eligibility and commits progress.
package retention

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Job struct {
	Endpoint, Namespace, Tail, Reference, Target string
	Revision, Keep, Limit                        int
	Interval                                     time.Duration
}

type command struct {
	Action    string `json:"action"`
	Reason    string `json:"reason"`
	Target    string `json:"target"`
	Reference string `json:"reference"`
	Revision  int    `json:"revision"`
	Keep      int    `json:"keep"`
	Limit     int    `json:"limit"`
}

type Progress struct {
	Phase, Reference                     string
	Epoch, NextGeneration, Keep, Changed int
}

type receipt struct {
	Action, Status, Root, Target string
	Revision                     int
	Batch                        Progress
}

var digest = regexp.MustCompile("^[a-f0-9]{64}$")
var segment = regexp.MustCompile("^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,127}$")
var ticket = regexp.MustCompile("^[A-Z][A-Z0-9]{1,15}-[0-9]{1,20}$")

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Run never follows redirects, takes a new target from a listing, or stores
// bearer credentials. A restart with the original parameters walks durable
// receipts until it reaches the first uncommitted step.
func (j Job) Run(ctx context.Context, transport http.RoundTripper, token string, report func(Progress)) error {
	u, err := url.Parse(j.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || !segment.MatchString(j.Namespace) || !segment.MatchString(j.Tail) ||
		!ticket.MatchString(j.Reference) || !digest.MatchString(j.Target) || j.Revision < 1 || j.Keep < 0 || j.Keep > 2147483647 || j.Limit < 1 || j.Limit > 256 ||
		j.Interval < 0 || token == "" || strings.ContainsAny(token, " \n\r\t") {
		return errors.New("invalid retention parameters")
	}
	u.Path = "/v1/namespaces/" + j.Namespace + "/registry/runs/" + j.Tail + "/recovery"
	client := http.Client{Transport: transport, Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cmd := command{"compactBatch", "history_limit", j.Target, j.Reference, j.Revision, j.Keep, j.Limit}
	var prev receipt
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		body, err := json.Marshal(cmd)
		if err != nil {
			return err
		}
		got, err := send(ctx, &client, u.String(), body, token)
		if err != nil {
			return err
		}
		b := got.Batch
		if got.Action != cmd.Action || got.Status != "COMPLETED" || got.Root == "" || !digest.MatchString(got.Target) || got.Target == cmd.Target ||
			got.Revision != j.Revision || b.Reference != j.Reference || b.Keep != j.Keep || b.Epoch <= 0 || b.NextGeneration < 0 || b.Changed < 0 ||
			(b.Phase != "check" && b.Phase != "apply" && b.Phase != "done") ||
			(prev.Root != "" && (got.Root != prev.Root || b.Epoch != prev.Batch.Epoch+1 || b.Changed < prev.Batch.Changed ||
				(prev.Batch.Phase == "apply" && b.Phase == "check") || (prev.Batch.Phase == b.Phase && b.NextGeneration <= prev.Batch.NextGeneration))) {
			return errors.New("invalid retention receipt")
		}
		if report != nil {
			report(b)
		}
		if b.Phase == "done" {
			return nil
		}
		prev = got
		cmd.Target = got.Target
		if err := wait(ctx, j.Interval); err != nil {
			return err
		}
	}
}

func send(ctx context.Context, c *http.Client, endpoint string, body []byte, token string) (receipt, error) {
	key := fmt.Sprintf("retention-%x", sha256.Sum256(body))
	var out receipt
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := wait(ctx, time.Duration(attempt)*time.Second); err != nil {
				return out, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return out, errors.New("invalid endpoint")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		resp, err := c.Do(req)
		if err != nil {
			continue
		}
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 16385))
		resp.Body.Close()
		if resp.StatusCode == 503 || resp.StatusCode == 502 || resp.StatusCode == 504 {
			continue
		}
		if resp.StatusCode != 200 {
			return out, fmt.Errorf("retention stopped at HTTP %d", resp.StatusCode)
		}
		if e != nil {
			continue
		}
		if len(raw) > 16384 || json.Unmarshal(raw, &out) != nil {
			return out, errors.New("invalid retention response")
		}
		return out, nil
	}
	return out, errors.New("delivery uncertain, resume with the same parameters")
}
