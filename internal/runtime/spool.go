package runtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// Stored is one result that the worker handed over and the broker has not
// yet acknowledged.
type Stored struct {
	// ID is the attempt ID. It is the broker's deduplication ID too.
	ID      string    `json:"id"`
	Subject string    `json:"subject"`
	Data    []byte    `json:"data"`
	Trace   string    `json:"traceparent,omitempty"`
	State   string    `json:"tracestate,omitempty"`
	Expires time.Time `json:"expires"`
}

// Spool keeps results across a restart of the Runtime. Put returns only when
// the result is as durable as the spool can make it.
type Spool interface {
	Put(Stored) error
	Delete(id string) error
	// Get reads one result and reports whether the spool holds it. It
	// reads no other result.
	Get(id string) (Stored, bool, error)
	All() ([]Stored, error)
}

// Memory is the spool of an embedded Runtime. It does not survive the
// process, as the worker's own state does not.
type Memory struct {
	mu sync.Mutex
	m  map[string]Stored
}

func (s *Memory) Put(v Stored) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]Stored{}
	}
	s.m[v.ID] = v
	return nil
}

func (s *Memory) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
	return nil
}

func (s *Memory) Get(id string) (Stored, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[id]
	return v, ok, nil
}

func (s *Memory) All() ([]Stored, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Stored, 0, len(s.m))
	for _, v := range s.m {
		out = append(out, v)
	}
	return out, nil
}

// Dir is the spool of a sidecar: one file for each result in a directory
// that only the sidecar mounts.
type Dir string

var spoolName = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

func (d Dir) Put(v Stored) error {
	if !spoolName.MatchString(v.ID) {
		return errors.New("runtime: invalid spool ID")
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// Write beside the final name and rename, so that a reader after a crash
	// sees a whole file or none.
	f, err := os.CreateTemp(string(d), ".put-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(string(d), v.ID+".json"))
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if dir, e := os.Open(string(d)); e == nil {
		_ = dir.Sync()
		dir.Close()
	}
	return nil
}

func (d Dir) Delete(id string) error {
	if !spoolName.MatchString(id) {
		return errors.New("runtime: invalid spool ID")
	}
	err := os.Remove(filepath.Join(string(d), id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (d Dir) Get(id string) (Stored, bool, error) {
	if !spoolName.MatchString(id) {
		return Stored{}, false, errors.New("runtime: invalid spool ID")
	}
	data, err := os.ReadFile(filepath.Join(string(d), id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Stored{}, false, nil
	}
	if err != nil {
		return Stored{}, false, err
	}
	var v Stored
	// As in All, a file that does not parse was not written by Put.
	if json.Unmarshal(data, &v) != nil || v.ID != id {
		return Stored{}, false, nil
	}
	return v, true, nil
}

func (d Dir) All() ([]Stored, error) {
	names, err := filepath.Glob(filepath.Join(string(d), "*.json"))
	if err != nil {
		return nil, err
	}
	var out []Stored
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var v Stored
		// A file that does not parse was not written by Put. Leave it.
		if json.Unmarshal(data, &v) == nil && v.ID+".json" == filepath.Base(name) && spoolName.MatchString(v.ID) {
			out = append(out, v)
		}
	}
	return out, nil
}
