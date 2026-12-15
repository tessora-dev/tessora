package sdk

import (
	"sync"
	"testing"
)

func TestT11(t *testing.T) {
	capacity := Capacity{Free: Resources{7000, 512, 4}}
	release, ok := capacity.Reserve(Resources{5500, 32, 1})
	if !ok {
		t.Fatal("initial reservation")
	}
	if _, ok = capacity.Reserve(Resources{2000, 32, 1}); ok {
		t.Fatal("overcommit")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); release() }()
	}
	wg.Wait()
	if capacity.Free != (Resources{7000, 512, 4}) {
		t.Fatal(capacity.Free)
	}
	if _, ok = capacity.Reserve(Resources{2000, 32, 1}); !ok {
		t.Fatal("leaked capacity")
	}
}

func TestText(t *testing.T) {
	const s = "é👩‍💻e\u0301"
	if Echo(s)["text"] != s || Length(s)["length"] != 6 {
		t.Fatal("Unicode changed")
	}
}
