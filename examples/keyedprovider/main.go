// Command keyedprovider is a local, fault-injected example only. A committed
// write loses its reply. Lookup never performs another write.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
)

type receipt struct {
	Key, Intent, ID string
	Signature       string `json:",omitempty"`
}

func main() {
	if len(os.Environ()) != 0 || (len(os.Args) != 4 && len(os.Args) != 5) {
		os.Exit(1)
	}
	key, intent := os.Args[2], os.Args[3]
	digest := regexp.MustCompile("^sha256:[a-f0-9]{64}$")
	if !digest.MatchString(key) || !digest.MatchString(intent) {
		os.Exit(1)
	}
	switch os.Args[1] {
	case "commit", "commit-signed":
		r := receipt{Key: key, Intent: intent, ID: "r" + strings.ToLower(rand.Text())}
		if os.Args[1] == "commit-signed" {
			// The test harness enrolls this disposable adapter before the write.
			// Only the commit process receives its ephemeral seed, over stdin.
			if len(os.Args) != 5 || !digest.MatchString(os.Args[4]) {
				os.Exit(1)
			}
			seed, err := io.ReadAll(io.LimitReader(os.Stdin, ed25519.SeedSize+1))
			if err != nil || len(seed) != ed25519.SeedSize {
				os.Exit(1)
			}
			message, _ := json.Marshal([]string{"tessora.fixture.receipt.v1", os.Args[4], key, intent, r.ID})
			r.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), message))
		}
		f, e := os.OpenFile(key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			os.Exit(1)
		}
		if json.NewEncoder(f).Encode(r) != nil || f.Sync() != nil || f.Close() != nil {
			os.Exit(1)
		}
		os.Exit(75)
	case "lookup":
		raw, e := os.ReadFile(key)
		if e != nil {
			os.Exit(1)
		}
		os.Stdout.Write(raw)
	case "inconclusive":
		os.Stdout.WriteString("{}")
	default:
		os.Exit(1)
	}
}
