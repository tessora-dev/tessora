package workload

import (
	"crypto/x509"
	"net/url"
	"testing"
	"time"
)

// The tenant and namespace come from deployment configuration. No value is
// built in, and an unsafe name never becomes a subject or an identity.
func TestCellFromEnv(t *testing.T) {
	for _, c := range []struct {
		tenant, namespace string
		ok                bool
	}{
		{"northwind", "pilot", true},
		{"acme", "staging", true},
		{"", "staging", false},
		{"acme", "", false},
		{"acme.staging", "x", false},
		{"acme", "a/b", false},
		{"Acme", "staging", false},
		{"acme", "*", false},
		{"acme", ">", false},
	} {
		t.Setenv("TESSORA_TENANT", c.tenant)
		t.Setenv("TESSORA_NAMESPACE", c.namespace)
		cell, err := FromEnv()
		if (err == nil) != c.ok {
			t.Fatalf("%q %q: %v", c.tenant, c.namespace, err)
		}
		if c.ok && (cell.Tenant != c.tenant || cell.Namespace != c.namespace || cell.Prefix() != "spiffe://tessora.internal/"+c.tenant+"/"+c.namespace+"/") {
			t.Fatal(cell)
		}
	}
}

func TestCellTrust(t *testing.T) {
	now := time.Now()
	cell := Cell{"northwind", "pilot"}
	pool := "dp_" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cert := func(uri string, life time.Duration) *x509.Certificate {
		u, err := url.Parse(uri)
		if err != nil {
			t.Fatal(err)
		}
		return &x509.Certificate{URIs: []*url.URL{u}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(life)}
	}
	for _, c := range []struct {
		uri, role string
		life      time.Duration
		want      bool
	}{
		{cell.Prefix() + "api", "api", time.Hour, true},
		{cell.Prefix() + "worker-" + pool, "worker-" + pool, time.Hour, true},
		{cell.Prefix() + "worker-" + pool, "worker-echo", time.Hour, false},
		{"spiffe://tessora.internal/acme/staging/api", "api", time.Hour, false},
		{"spiffe://tessora.internal/northwind/other/api", "api", time.Hour, false},
		{cell.Prefix() + "api", "api", 48 * time.Hour, false},
		{cell.Prefix(), "", time.Hour, false},
		{cell.Prefix() + "api/extra", "api/extra", time.Hour, false},
	} {
		if got := cell.Trusted(cert(c.uri, c.life), c.role, now); got != c.want {
			t.Errorf("%s as %q: %v", c.uri, c.role, got)
		}
	}
	if (Cell{}).Trusted(cert("spiffe://tessora.internal///api", time.Hour), "api", now) || (Cell{}).Prefix() != "" {
		t.Fatal("unconfigured cell trusted a certificate")
	}
}
