// Package pack is the public, data-only extension contract for Tessora.
// A bundle never carries executable code, tenant grants or credentials.
package pack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

const Version = "tessora.pack/v1"
const MaxSize = 256 << 10

type Identity struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Title   string `json:"title"`
}
type Bundle struct {
	API      string    `json:"apiVersion"`
	Editions []Edition `json:"editions"`
}
type Edition struct {
	Identity
	Tasks []Task `json:"tasks"`
}
type Ports map[string]string
type Task struct {
	Uses    string `json:"uses"`
	Effect  string `json:"effect"`
	Inputs  Ports  `json:"inputs"`
	Outputs Ports  `json:"outputs"`
}

var id = regexp.MustCompile("^[a-z][a-z0-9_]{0,30}$")
var semver = regexp.MustCompile("^(0|[1-9][0-9]{0,5})([.](0|[1-9][0-9]{0,5})){2}$")
var invalid = errors.New("invalid pack declaration")

func (i Identity) Valid() bool {
	return id.MatchString(i.ID) && semver.MatchString(i.Version) && strings.TrimSpace(i.Title) != "" && len(i.Title) <= 160 && utf8.ValidString(i.Title)
}
func (p Ports) valid() bool {
	if len(p) == 0 || len(p) > 32 {
		return false
	}
	for k, v := range p {
		if _, ok := ParsePort(v); !id.MatchString(k) || !ok {
			return false
		}
	}
	return true
}
func (t Task) Valid() bool {
	for _, v := range t.Outputs {
		if s, ok := ParsePort(v); !ok || s.Type == "artifact" {
			return false
		}
	}
	name, v, _ := strings.Cut(t.Uses, "@")
	owner, op, _ := strings.Cut(name, ".")
	switch owner {
	case "text", "lab", "agent", "effect":
		return false
	}
	return id.MatchString(owner) && id.MatchString(op) && semver.MatchString(v) && t.Effect == "pure" && t.Inputs.valid() && t.Outputs.valid()
}

func Pin(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Task identity is independent of the edition so upgrades can keep old readers.
func (t Task) Digest() string {
	b, _ := json.Marshal(t)
	return Pin(b)
}
func (t Task) Pool() string { return "dp_" + t.Digest() }

func (b Bundle) Encode() ([]byte, error) {
	if b.API != Version || len(b.Editions) < 1 || len(b.Editions) > 16 {
		return nil, invalid
	}
	seen := map[string]bool{}
	tasks := map[string]string{}
	for _, e := range b.Editions {
		if !e.Valid() || e.ID != b.Editions[0].ID || seen[e.Version] || e.Tasks == nil || len(e.Tasks) > 32 {
			return nil, invalid
		}
		seen[e.Version] = true
		local := map[string]bool{}
		for _, t := range e.Tasks {
			if !t.Valid() || !strings.HasPrefix(t.Uses, e.ID+".") || local[t.Uses] {
				return nil, invalid
			}
			if prev, ok := tasks[t.Uses]; ok && prev != t.Digest() {
				return nil, invalid
			}
			local[t.Uses] = true
			tasks[t.Uses] = t.Digest()
		}
	}
	if len(tasks) == 0 || len(tasks) > 64 {
		return nil, invalid
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil || len(data) >= MaxSize {
		return nil, invalid
	}
	return append(data, '\n'), nil
}

// Parse requires the exact SDK encoding, including the final LF. This rejects
// unknown, duplicate, case-aliased and missing fields even with a fresh pin.
func Parse(data []byte, pin string) (Bundle, error) {
	var b Bundle
	if len(data) > MaxSize || Pin(data) != pin || json.Unmarshal(data, &b) != nil {
		return Bundle{}, invalid
	}
	canonical, err := b.Encode()
	if err != nil || !bytes.Equal(data, canonical) {
		return Bundle{}, invalid
	}
	return b, nil
}
