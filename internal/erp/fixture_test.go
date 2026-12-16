package erp

import (
	"strings"
	"testing"
)

func TestImmutableProviderKey(t *testing.T) {
	f := Fixture{Dir: t.TempDir()}
	in := Intent{Kind: "pay", Key: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64), Currency: "TWD", Amount: "50000", PO: "po", Vendor: "A", Invoice: "invoice", Destination: "fixture-A"}
	if _, err := f.Lookup(in); err != Unknown {
		t.Fatal("missing file is not proof of refusal")
	}
	receipt, err := f.Submit(in)
	if err != nil || receipt == "" {
		t.Fatal(err)
	}
	if again, err := f.Submit(in); err != nil || again != receipt {
		t.Fatal(again, err)
	}
	in.Destination = "fixture-C"
	if _, err := f.Submit(in); err != Unknown {
		t.Fatal("accepted conflicting payload")
	}
	if n, err := f.Count("pay"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
