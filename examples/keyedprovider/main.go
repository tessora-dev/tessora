// Command keyedprovider is a local, fault-injected example only. A committed
// write loses its reply. Lookup never performs another write.
package main

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

type receipt struct{ Key, Intent, ID string }

func main() {
	if len(os.Args) != 4 || len(os.Environ()) != 0 {
		os.Exit(1)
	}
	key, intent := os.Args[2], os.Args[3]
	digest := regexp.MustCompile("^sha256:[a-f0-9]{64}$")
	if !digest.MatchString(key) || !digest.MatchString(intent) {
		os.Exit(1)
	}
	switch os.Args[1] {
	case "commit":
		f, e := os.OpenFile(key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			os.Exit(1)
		}
		if json.NewEncoder(f).Encode(receipt{key, intent, "r" + strings.ToLower(rand.Text())}) != nil || f.Sync() != nil || f.Close() != nil {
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
