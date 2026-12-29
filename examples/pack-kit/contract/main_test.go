package main

import (
	"example.com/tessora/sdk/go/pack"
	"example.com/tessora/sdk/go/pack/author"
	"testing"
)

func TestCompatibility(t *testing.T) {
	pair := func() pack.Bundle {
		return author.Pair("demo", "Demo", "check", pack.Ports{"a": "string"}, pack.Ports{"b": "boolean"})
	}
	raw, err := pair().Encode()
	if err != nil || !compatible("demo", raw) || compatible("other", raw) || compatible("demo", append(raw, ' ')) {
		t.Fatal("canonical pair")
	}
	for _, mutate := range []func(*pack.Bundle){
		func(b *pack.Bundle) { b.Editions[1].Tasks = b.Editions[1].Tasks[1:] },
		func(b *pack.Bundle) { b.Editions[1].Tasks[1].Uses = "demo.check@1.2.0" },
		func(b *pack.Bundle) { b.Editions[1].Tasks[1].Inputs = pack.Ports{"a": "boolean"} },
		func(b *pack.Bundle) { b.Editions[1].Version = "2.0.0" },
	} {
		b := pair()
		mutate(&b)
		raw, err := b.Encode()
		if err != nil || compatible("demo", raw) {
			t.Fatal("wrong compatibility result", err)
		}
	}
}
