package domainpack_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Include transitive dependencies but exclude tests and the host composition roots.
func TestPlatformDependencyBoundary(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "../...")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, b)
	}
	seen := false
	for _, path := range strings.Fields(string(b)) {
		if path == "example.com/tessora/internal/store" {
			seen = true
		}
		if path == "example.com/tessora/examples" || strings.HasPrefix(path, "example.com/tessora/examples/") {
			t.Errorf("application imported by platform: %s", path)
		}
	}
	if !seen {
		t.Fatal("dependency walk omitted store")
	}
}
