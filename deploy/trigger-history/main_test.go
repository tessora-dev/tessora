package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	valid := `{"tenant":"acme","namespace":"lab","reference":"OPS-25","fingerprint":"` + strings.Repeat("a", 64) + `","rule":{"id":"prior","kind":"webhook","version":1,"limit":1,"release":"archived_private"}}`
	var out bytes.Buffer
	if err := render(strings.NewReader(valid), &out); err != nil || strings.Contains(out.String(), "archived_private") || !strings.Contains(out.String(), "\\set pin 6a9bde9811475112ffb381bc0aca85c035a4eb555e236b97b23ee52fe8f9ee97") {
		t.Fatal("valid history")
	}
	for _, change := range [][2]string{{"acme", "acme\\n"}, {"prior", "x;SELECT"}, {"lab", "lab'"}, {"OPS-25", "OPS-1\\n"}, {"webhook", "cron"}, {"aaaa", "AAAa"}, {`"limit":1`, `"limit":1,"limit":2`}, {`"limit":1`, `"limit":1,"key":"invalid"`}} {
		out.Reset()
		if render(strings.NewReader(strings.Replace(valid, change[0], change[1], 1)), &out) == nil || out.Len() != 0 {
			t.Fatal("invalid history", change[0])
		}
	}
}
