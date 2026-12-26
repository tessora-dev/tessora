package workload

import (
	"errors"
	"net"
	"testing"

	"github.com/nats-io/nats.go"
)

type unavailable struct{}

func (unavailable) Dial(string, string) (net.Conn, error) { return nil, errors.New("offline") }

func TestDisconnectedPublishRefused(t *testing.T) {
	nc, err := ConnectBroker("nats://127.0.0.1:4222", nats.RetryOnFailedConnect(true), nats.SetCustomDialer(unavailable{}))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	if !nc.IsReconnecting() {
		t.Fatal("expected outage")
	}
	if err := nc.Publish("fixture.probe", []byte("probe")); !errors.Is(err, nats.ErrReconnectBufExceeded) {
		t.Fatalf("disconnected publish returned %v", err)
	}
}
