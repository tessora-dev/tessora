//go:build !unix

package issuer

import (
	"net"
	"testing"
)

func TestAgentUnsupported(t *testing.T) {
	conn, err := dialAgent("agent", func(string, string) (net.Conn, error) {
		t.Fatal("unexpected agent connection")
		return nil, nil
	})
	if conn != nil || err == nil {
		t.Fatal("expected unsupported platform error")
	}
}
