package registry

import (
	"bytes"
	"os"
	"testing"
)

func TestSignedTextParity(t *testing.T) {
	for _, file := range []string{"echo.json", "length.json"} {
		original, err := os.ReadFile("../../examples/" + file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := textManifests.ReadFile(file)
		if err != nil || !bytes.Equal(original, got) {
			t.Fatalf("%s differs from original: %v", file, err)
		}
	}
	cat, err := Development()
	if err != nil || len(cat.Providers) != 2 || !signed(cat) {
		t.Fatal("invalid text catalog", err)
	}
	if signed(&Catalog{Providers: map[string]Capability{}}) {
		t.Fatal("accepted missing providers")
	}
}
