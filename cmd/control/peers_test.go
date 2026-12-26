package main

import (
	"crypto/tls"
	"example.com/tessora/internal/workload"
	"testing"
)

func TestWriterRouting(t *testing.T) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13}
	for _, value := range []string{"", "postgres-east.data.svc,postgres-west.data.svc"} {
		pool, err := writerConfig("scheduler", cfg, value)
		if err != nil {
			t.Fatal(err)
		}
		conn := pool.ConnConfig
		if conn.ValidateConnect == nil || conn.ConnectTimeout <= 0 || conn.TLSConfig.ServerName != "postgres.data.svc" || conn.TLSConfig.InsecureSkipVerify {
			t.Fatal("unverified writer")
		}
		if value == "" {
			if conn.Host != "postgres.data.svc" || len(conn.Fallbacks) != 0 {
				t.Fatal("changed default")
			}
		} else {
			if conn.Host != "postgres-east.data.svc" || len(conn.Fallbacks) != 1 {
				t.Fatal("lost ordered peers")
			}
			alt := conn.Fallbacks[0]
			if alt.Host != "postgres-west.data.svc" || alt.Port != conn.Port || alt.TLSConfig == nil || alt.TLSConfig.ServerName != "postgres.data.svc" || alt.TLSConfig.InsecureSkipVerify || alt.TLSConfig == conn.TLSConfig {
				t.Fatal("unverified fallback")
			}
		}
	}
	if cfg.ServerName != "" {
		t.Fatal("mutated shared identity")
	}
	if _, err := workload.DataPeers("nats-1.data.svc,nats-2.data.svc,nats-3.data.svc", "nats", 3); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"postgres-1.data.svc", "postgres-1.data.svc,postgres-1.data.svc", "postgres-1.data.svc,postgres-.data.svc", "postgres-a.data.svc,postgres-b.evil.data.svc", "postgres-a.data.svc,nats-1.data.svc", "postgres-a.data.svc,postgres-b.data.svc:123", "postgres-a.data.svc,postgres-u@x.data.svc"} {
		if _, err := writerConfig("scheduler", cfg, bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
