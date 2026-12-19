package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Only the isolated, consumer-free election stream may be sealed.
const sealedStreamError = 10109
const electionStream = "ELECTION"
const electionSubject = "probe.election"

func marker(id string) *nats.Msg {
	m := nats.NewMsg(electionSubject)
	m.Header.Set(jetstream.MsgIDHeader, id)
	m.Header.Set(jetstream.ExpectedStreamHeader, electionStream)
	m.Data = []byte("synthetic/" + id)
	return m
}

// Compare every sequence to the independent attempt journal. The first
// and last entries are acknowledged barriers. Interior entries are an
// ordered subset of ambiguous writes, each permitted at most once.
func reconcile(records []*jetstream.RawStreamMsg, ids []string) ([]string, error) {
	if len(ids) < 2 || len(records) < 2 || len(records) > len(ids) {
		return nil, errors.New("incomplete election inventory")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			return nil, errors.New("invalid attempt journal")
		}
		seen[id] = true
	}
	next := 0
	var late []string
	for i, m := range records {
		if m == nil || m.Sequence != uint64(i+1) || m.Subject != electionSubject || len(m.Header.Values(jetstream.MsgIDHeader)) != 1 {
			return nil, fmt.Errorf("invalid election record at %d", i+1)
		}
		id := m.Header.Get(jetstream.MsgIDHeader)
		offset := slices.Index(ids[next:], id)
		if offset < 0 || string(m.Data) != "synthetic/"+id {
			return nil, fmt.Errorf("unexplained commit at %d", m.Sequence)
		}
		next += offset + 1
		switch i {
		case 0:
			if next != 1 {
				return nil, errors.New("missing opening barrier")
			}
		case len(records) - 1:
			if next != len(ids) {
				return nil, errors.New("missing closing barrier")
			}
		default:
			late = append(late, id)
		}
	}
	return late, nil
}

func inventory(ctx context.Context, s jetstream.Stream, ids []string, cut uint64, sealed bool) ([]string, error) {
	info, err := s.Info(ctx)
	if err != nil {
		return nil, err
	}
	c, state := info.Config, info.State
	if c.Sealed != sealed || state.FirstSeq != 1 || state.LastSeq != cut || state.Msgs != cut || state.NumDeleted != 0 || cut > uint64(len(ids)) || state.Consumers != 0 {
		return nil, errors.New("unsealed, incomplete or changed election stream")
	}
	var records []*jetstream.RawStreamMsg
	for seq := uint64(1); seq <= cut; seq++ {
		m, err := s.GetMsg(ctx, seq)
		if err != nil {
			return nil, err
		}
		records = append(records, m)
	}
	return reconcile(records, ids)
}

type cutReceipt struct {
	Created  time.Time
	IDs      []string
	Sequence uint64
}

func (r cutReceipt) matches(info *jetstream.StreamInfo, ids []string) bool {
	return !r.Created.IsZero() && r.Created.Equal(info.Created) && slices.Equal(r.IDs, ids) &&
		r.Sequence >= 2 && r.Sequence <= uint64(len(ids)) && r.Sequence == info.State.LastSeq
}

func election(nc *nats.Conn, dir, mode string, ids []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if mode == "attempt" {
		if len(ids) != 1 {
			return errors.New("expected one attempt")
		}
		// No JetStream client retries. Timeout is ambiguous, not rejection.
		_, err := nc.RequestMsg(marker(ids[0]), time.Second)
		if flush := nc.FlushTimeout(3 * time.Second); flush != nil {
			return flush
		}
		if e := nc.LastError(); e != nil {
			return e
		}
		switch {
		case errors.Is(err, nats.ErrTimeout):
			fmt.Println("unknown")
		case errors.Is(err, nats.ErrNoResponders):
			fmt.Println("unrouted")
		default:
			return errors.New("unexpected response during minority publish")
		}
		return nil
	}
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	s, err := js.Stream(ctx, electionStream)
	if err != nil {
		return err
	}
	info := s.CachedInfo()
	cfg := info.Config
	if cfg.Name != electionStream || !slices.Equal(cfg.Subjects, []string{electionSubject}) || cfg.Replicas != 3 || cfg.Storage != jetstream.FileStorage || info.State.Consumers != 0 || cfg.Mirror != nil || len(cfg.Sources) != 0 {
		return errors.New("unsafe election stream")
	}
	switch mode {
	case "open":
		if len(ids) != 1 || info.State.Msgs != 0 {
			return errors.New("expected fresh election stream")
		}
		ack, err := js.PublishMsg(ctx, marker(ids[0]), jetstream.WithRetryAttempts(0))
		if err != nil {
			return err
		}
		if ack.Stream != electionStream || ack.Sequence != 1 || ack.Duplicate {
			return errors.New("invalid opening barrier")
		}
		return nil
	case "seal", "audit", "crash", "resume":
		if len(ids) < 2 || len(ids) > 5 {
			return errors.New("invalid journal length")
		}
		cut := info.State.LastSeq
		if mode == "seal" || mode == "crash" {
			if cfg.Sealed {
				return errors.New("already sealed")
			}
			// Serialize behind any old leader proposals before freezing the prefix.
			ack, err := js.PublishMsg(ctx, marker(ids[len(ids)-1]), jetstream.WithRetryAttempts(0))
			if err != nil {
				return err
			}
			if ack.Stream != electionStream || ack.Duplicate {
				return errors.New("invalid closing barrier")
			}
			cut = ack.Sequence
			if mode == "crash" {
				// The supervisor owns the evidence file and survives this process.
				if err := json.NewEncoder(os.Stdout).Encode(cutReceipt{info.Created, ids, cut}); err != nil {
					return err
				}
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
		}
		if mode == "resume" {
			raw, err := os.ReadFile(filepath.Join(dir, "cut.json"))
			if err != nil {
				return err
			}
			var r cutReceipt
			if json.Unmarshal(raw, &r) != nil || !r.matches(info, ids) {
				return errors.New("closing acknowledgment does not match retained stream")
			}
			if _, err := inventory(ctx, s, ids, cut, cfg.Sealed); err != nil {
				return err
			}
		}
		if mode == "seal" || (mode == "resume" && !cfg.Sealed) {
			cfg.Sealed = true
			s, err = js.UpdateStream(ctx, cfg)
			if err != nil {
				return err
			}
		}
		late, err := inventory(ctx, s, ids, cut, true)
		if err != nil {
			return err
		}
		if mode == "seal" || mode == "resume" {
			// Challenge the retired subject. Require a broker rejection, never a timeout.
			_, err = js.PublishMsg(ctx, marker(ids[0]+"-stale"), jetstream.WithRetryAttempts(0))
			var api *jetstream.APIError
			if !errors.As(err, &api) || api.ErrorCode != sealedStreamError {
				return fmt.Errorf("expected sealed-stream rejection, got %v", err)
			}
			fmt.Fprintln(os.Stderr, "sealed stream rejected stale publish", api.ErrorCode)
			if _, err = inventory(ctx, s, ids, cut, true); err != nil {
				return err
			}
		}
		for _, id := range late {
			fmt.Println(id)
		}
		return nil
	default:
		return errors.New("unexpected election operation")
	}
}
