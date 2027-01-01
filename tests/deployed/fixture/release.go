package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/sdk/go/pack"
)

// release acts as the Pack's developer, as its independent builder and as
// the reconciliation authority. It writes what each hands to an operator.
func release(args []string) {
	if len(args) != 4 {
		os.Exit(2)
	}
	dir, tenant, namespace, image := args[0], args[1], args[2], args[3]
	raw, err := (pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: "inspection", Title: "Equipment inspection", Version: "1.0.0"}, Tasks: []pack.Task{task}}}}).Encode()
	must(err, "bundle")
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	must(err, "publisher key")
	now := time.Now().Unix()
	r := pack.Release{API: pack.ReleaseVersion, Publisher: pack.Pin(pk), Tenant: tenant, Namespace: namespace, BundleSHA256: pack.Pin(raw), Images: map[string]string{uses: image}, NotBefore: now - 60, Expires: now + 6*3600}
	message, err := r.Message()
	must(err, "release")
	envelope, err := (pack.Envelope{Release: r, Signature: hex.EncodeToString(ed25519.Sign(sk, message))}).Encode()
	must(err, "envelope")
	// The builder attests which source produced the signed release.
	bk, bs, err := ed25519.GenerateKey(rand.Reader)
	must(err, "builder key")
	source := []byte("tests/deployed/fixture at image " + image + "\n")
	b := pack.Build{API: pack.BuildVersion, Developer: developer, Builder: pack.Pin(bk), SourceSHA256: pack.Pin(source), ReleaseSHA256: pack.Pin(envelope)}
	message, err = b.Message()
	must(err, "build")
	proof, err := (pack.Attestation{Build: b, Signature: hex.EncodeToString(ed25519.Sign(bs, message))}).Encode()
	must(err, "proof")
	v, err := pack.VerifyRelease(raw, envelope, pack.Pin(raw), hex.EncodeToString(pk), tenant, namespace, time.Now())
	must(err, "verification")
	v, err = v.WithBuild(proof, hex.EncodeToString(bk))
	must(err, "provenance")
	catalog, err := domainpack.FromRelease(v)
	must(err, "catalog")
	p, err := catalog.Load("inspection@1.0.0")
	must(err, "edition")
	authority, seed, err := ed25519.GenerateKey(rand.Reader)
	must(err, "reconciliation key")
	for name, data := range map[string][]byte{"pack.json": raw, "release.json": envelope, "proof.json": proof, "reconciliation.key": []byte(hex.EncodeToString(seed.Seed()))} {
		must(os.WriteFile(filepath.Join(dir, name), data, 0o600), name)
	}
	must(json.NewEncoder(os.Stdout).Encode(map[string]string{
		"selector": p.Selector(), "pin": pack.Pin(raw), "publisherKey": hex.EncodeToString(pk), "publisher": v.Permit().Publisher,
		"builderKey": hex.EncodeToString(bk), "builder": b.Builder, "developer": developer, "source": b.SourceSHA256, "release": b.ReleaseSHA256,
		"permit": v.Permit().Digest, "pool": p.Pool(uses), "reconciliation": hex.EncodeToString(authority),
	}), "summary")
}

// streams provisions JetStream as the cell's broker operator, with the
// bootstrap identity. Control roles and workers cannot create any of this.
// A pool is a name, or name:slots for a pool that the cell's
// TESSORA_POOL_LIMITS gives more than one slot: its consumer hands out
// twice as many dispatches that are not yet claimed.
func streams(args []string) {
	if len(args) < 6 {
		os.Exit(2)
	}
	server, ca, cert, key, tenant, pools := args[0], args[1], args[2], args[3], args[4], args[5:]
	pem, err := os.ReadFile(ca)
	must(err, "authority")
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		must(errors.New("no certificate"), "authority")
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	must(err, "bootstrap identity")
	nc, err := nats.Connect(server, nats.Secure(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair}}))
	must(err, "broker")
	defer nc.Close()
	js, err := jetstream.New(nc)
	must(err, "JetStream")
	deadline := time.Now().Add(100 * time.Second)
	// A request sent while the cluster is still electing its metadata
	// leader gets no answer at all. Every call is idempotent, so retry.
	settle := func(name string, call func(context.Context) error) {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := call(ctx)
			cancel()
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				must(err, name)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	create := func(cfg jetstream.StreamConfig) {
		cfg.Storage, cfg.Replicas, cfg.MaxMsgSize = jetstream.FileStorage, 3, 65536
		settle(cfg.Name, func(ctx context.Context) error {
			_, err := js.CreateOrUpdateStream(ctx, cfg)
			return err
		})
	}
	consumer := func(stream, durable, filter string, pending int) {
		settle(durable, func(ctx context.Context) error {
			_, err := js.CreateOrUpdateConsumer(ctx, stream, jetstream.ConsumerConfig{Durable: durable, FilterSubject: filter, AckPolicy: jetstream.AckExplicitPolicy, AckWait: 90 * time.Second, MaxDeliver: 10, MaxAckPending: pending, Replicas: 3})
			return err
		})
	}
	create(jetstream.StreamConfig{Name: "WORK", Subjects: []string{"cmd.v1.*.*.pure"}, Retention: jetstream.WorkQueuePolicy, Discard: jetstream.DiscardNew, DiscardNewPerSubject: true, MaxMsgsPerSubject: 32})
	create(jetstream.StreamConfig{Name: "RESULTS", Subjects: []string{"evt.v1.*.*.result"}, Retention: jetstream.LimitsPolicy, MaxAge: 24 * time.Hour})
	for _, pool := range pools {
		pool, slots, sized := strings.Cut(pool, ":")
		n := 1
		if sized {
			n, err = strconv.Atoi(slots)
			if err != nil || n < 1 || n > 512 {
				must(errors.New(slots), "slots of pool "+pool)
			}
		}
		// Twice the slots, as the Controller sizes it where it creates
		// the consumer itself: transport.WorkPending.
		consumer("WORK", "work-"+tenant+"-"+pool, "cmd.v1."+tenant+"."+pool+".pure", 2*n)
	}
	consumer("RESULTS", "kernel-"+tenant, "evt.v1."+tenant+".*.result", 4)
}
