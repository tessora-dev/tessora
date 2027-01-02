package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"example.com/tessora/internal/workload"
	"example.com/tessora/sdk/go/pack"
)

// deployment is everything an operator chooses for one cell. Every role of
// the cell reads the same values, once, at startup.
type deployment struct {
	cell    workload.Cell
	catalog *domainpack.Catalog
	pack    *domainpack.Pack
	// recovery mounts the operator's workflow status and recovery route.
	recovery bool
	// reconciliation is the public key of the independent authority whose
	// signed statement closes an incident. It mounts incident review.
	reconciliation string
	// recoverOwn lets the person who started a run recover it. Off unless
	// the deployment asks: the core's policy refuses it by default.
	recoverOwn bool
	oidc       *transport.OIDCConfig
	oidcSecret string
	oidcRoots  string
	// sidecarOnly names the pools that refuse an embedded Runtime.
	sidecarOnly []string
	// poolLimits holds the pools whose lease, task time or slots depart
	// from the defaults.
	poolLimits map[string]store.PoolLimits
	// replyRoles names the outside systems that may answer a wait. Each
	// proves itself with a certificate of the cell whose role is reply-
	// followed by the name. With none, the reply entry is not mounted.
	replyRoles []string
}

var replyRole = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

var poolName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,95}$")

var errConfiguration = errors.New("invalid deployment configuration")

// configure fails closed. A partly configured feature never starts as a
// weaker one. There is no default tenant, namespace or Pack.
func configure(getenv func(string) string, now time.Time) (deployment, error) {
	d := deployment{cell: workload.Cell{Tenant: getenv("TESSORA_TENANT"), Namespace: getenv("TESSORA_NAMESPACE")}}
	if !d.cell.Valid() {
		return deployment{}, errConfiguration
	}
	selector, file, pin := getenv("TESSORA_DOMAIN_PACK"), getenv("TESSORA_PACK_FILE"), getenv("TESSORA_PACK_SHA256")
	receipt, publisher := getenv("TESSORA_PACK_RELEASE"), getenv("TESSORA_PACK_PUBLISHER")
	proof, builder := getenv("TESSORA_PACK_PROOF"), getenv("TESSORA_PACK_BUILDER")
	if selector+file+pin+receipt+publisher+proof+builder != "" {
		// Only a publisher-signed release scoped to this cell. The unsigned
		// development mode of the lab server does not exist here.
		if selector == "" || file == "" || pin == "" || receipt == "" || publisher == "" || (proof == "") != (builder == "") {
			return deployment{}, errConfiguration
		}
		v, err := pack.LoadAttested(file, receipt, pin, publisher, d.cell.Tenant, d.cell.Namespace, proof, builder, now)
		if err != nil {
			return deployment{}, errConfiguration
		}
		if d.catalog, err = domainpack.FromRelease(v); err != nil {
			return deployment{}, errConfiguration
		}
		if d.pack, err = d.catalog.Load(selector); err != nil || d.pack.Selector() != selector || d.pack.Permit().Digest == "" {
			return deployment{}, errConfiguration
		}
	}
	issuer, client, redirect := getenv("TESSORA_OIDC_ISSUER"), getenv("TESSORA_OIDC_CLIENT_ID"), getenv("TESSORA_OIDC_REDIRECT_URL")
	d.oidcSecret, d.oidcRoots = getenv("TESSORA_OIDC_SECRET_FILE"), getenv("TESSORA_OIDC_CA_FILE")
	if issuer+client+redirect+d.oidcSecret+d.oidcRoots != "" {
		if issuer == "" || client == "" || redirect == "" {
			return deployment{}, errConfiguration
		}
		d.oidc = &transport.OIDCConfig{Issuer: issuer, ClientID: client, RedirectURL: redirect}
	}
	switch getenv("TESSORA_WORKFLOW_RECOVERY") {
	case "", "0":
	case "1":
		// An operator route without member login could never be used.
		if d.oidc == nil {
			return deployment{}, errConfiguration
		}
		d.recovery = true
	default:
		return deployment{}, errConfiguration
	}
	switch getenv("TESSORA_RECOVER_OWN_RUN") {
	case "", "0":
	case "1":
		if !d.recovery {
			return deployment{}, errConfiguration
		}
		d.recoverOwn = true
	default:
		return deployment{}, errConfiguration
	}
	if key := getenv("TESSORA_RECONCILIATION_KEY"); key != "" {
		// The review by two people is the process management module's. A
		// build without it would hold the key and review nothing.
		if !reviews || !d.recovery || !store.ValidReconciliationKey(key) {
			return deployment{}, errConfiguration
		}
		d.reconciliation = key
	}
	if raw := getenv("TESSORA_SIDECAR_ONLY_POOLS"); raw != "" {
		// A list with a name that cannot be a pool would leave a pool open
		// that the operator meant to close.
		for _, name := range strings.Split(raw, ",") {
			if !poolName.MatchString(name) || slices.Contains(d.sidecarOnly, name) {
				return deployment{}, errConfiguration
			}
			d.sidecarOnly = append(d.sidecarOnly, name)
		}
	}
	if raw := getenv("TESSORA_REPLY_ROLES"); raw != "" {
		// A name that cannot be a role would leave out a system that the
		// operator meant to admit, or admit one under another name.
		for _, name := range strings.Split(raw, ",") {
			if !replyRole.MatchString(name) || slices.Contains(d.replyRoles, name) {
				return deployment{}, errConfiguration
			}
			d.replyRoles = append(d.replyRoles, name)
		}
	}
	// Every role reads the same limits. A role that read a shorter lease
	// than its peers would renew a task for less time than they granted.
	var err error
	if d.poolLimits, err = store.ParsePoolLimits(getenv("TESSORA_POOL_LIMITS")); err != nil {
		return deployment{}, errConfiguration
	}
	return d, nil
}

func (d deployment) store(db store.Store) store.Store {
	db.Pack, db.PackCatalog = d.pack, d.catalog
	db.WorkflowRecovery, db.ReconciliationKey = d.recovery, d.reconciliation
	db.Incidents = store.Operators{Initiator: d.recoverOwn}
	db.PoolLimits = d.poolLimits
	return db
}

// login reads the files that only the api role mounts.
func (d deployment) login() (transport.OIDCConfig, error) {
	c := *d.oidc
	if d.oidcSecret != "" {
		data, err := os.ReadFile(d.oidcSecret)
		if err != nil || len(strings.TrimSpace(string(data))) == 0 {
			return c, errConfiguration
		}
		c.ClientSecret = strings.TrimSpace(string(data))
	}
	if d.oidcRoots != "" {
		// A private issuer. Trust exactly this bundle for the issuer, not
		// the cell's own authority and not the system roots.
		data, err := os.ReadFile(d.oidcRoots)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(data) {
			return c, errConfiguration
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = tlsRoots(roots)
		transport.Proxy = nil
		c.Client = &http.Client{Timeout: 10 * time.Second, Transport: transport}
	}
	return c, nil
}

func tlsRoots(roots *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
}
