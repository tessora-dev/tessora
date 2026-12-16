package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/workload"
)

// Use real TLS client certificate verification and the actual staging mux.
func TestStagingIdentity(t *testing.T) {
	now := time.Now()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(72 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	check(t, err)
	ca, err = x509.ParseCertificate(der)
	check(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	api := httptest.NewUnstartedServer(StagingHandler(store.Store{}))
	api.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}
	api.StartTLS()
	defer api.Close()
	for _, c := range []struct {
		uri  string
		life time.Duration
		want int
	}{
		{workload.Prefix + "worker-echo", time.Hour, 403},
		{workload.Prefix + "worker-length", time.Hour, 403},
		{workload.Prefix + "worker-echo", 48 * time.Hour, 401},
		{"spiffe://tessora.internal/other/staging/worker-echo", time.Hour, 401},
		{workload.Prefix + "lab-user", time.Hour, 401},
	} {
		uri, e := url.Parse(c.uri)
		check(t, e)
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		check(t, e)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(c.life), URIs: []*url.URL{uri}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, e := x509.CreateCertificate(rand.Reader, leaf, ca, pub, key)
		check(t, e)
		transport := api.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.Certificates = []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}}
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		req, e := http.NewRequest("GET", api.URL+"/v1/namespaces/staging/executions/example", nil)
		check(t, e)
		req.Header.Set("Authorization", "Bearer lab-user")
		res, e := client.Do(req)
		check(t, e)
		res.Body.Close()
		client.CloseIdleConnections()
		if res.StatusCode != c.want {
			t.Errorf("unexpected role admission %s: %d", c.uri, res.StatusCode)
		}
	}
}
