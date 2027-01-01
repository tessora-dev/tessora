// Command runtime is the Runtime sidecar of a worker pod. The worker beside
// it calls it over local REST and holds none of Tessora's credentials. The
// sidecar speaks the Runtime protocol to the Controller over NATS.
// design/runtime-contract.md is its contract.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/workload"
)

// version is what the sidecar reports at registration.
var version = "0.1.0"

const probeAddress = "127.0.0.1:7411"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "live" || os.Args[1] == "ready") {
		if !probe(os.Args[1]) {
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("role", "runtime"))
	if err := run(); err != nil {
		slog.Error("runtime sidecar stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func probe(path string) bool {
	address := os.Getenv("TESSORA_RUNTIME_PROBE")
	if address == "" {
		address = probeAddress
	}
	r, err := (&http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}).Get("http://" + address + "/" + path)
	if err != nil {
		return false
	}
	defer r.Body.Close()
	return r.StatusCode == 200
}

// loopback says whether a TCP listener address is reachable from this pod
// alone. The local interface and the probes are for the containers of one
// pod, which share its loopback device.
func loopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// tokenFile is the bearer token that the worker container reads from a
// volume it shares with the sidecar. The sidecar creates it when it is
// missing, replaces it when it is an empty file, and reads it at every
// request, so a rotation is seen whatever it does to the file's size and
// time.
type tokenFile struct {
	path string
}

// maxToken is the most bytes of the file that count as a token.
const maxToken = 4096

func (t *tokenFile) create() error {
	info, err := os.Lstat(t.path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	// A file with content, a link or anything else that is not a plain file
	// is the pod's token as someone else set it up.
	if !missing && (!info.Mode().IsRegular() || info.Size() > 0) {
		return nil
	}
	// The token is written to a file of its own beside the path and then
	// published whole, so neither an interrupted start nor a worker that
	// reads early sees an empty or partial token.
	f, err := os.CreateTemp(filepath.Dir(t.path), ".tessora-token-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(rand.Text() + rand.Text())
	// The worker may run as another user. The volume is shared with it alone.
	if err == nil {
		err = f.Chmod(0644)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if !missing {
		return os.Rename(f.Name(), t.path)
	}
	// A link fails when a token appeared in the meantime. That one stays.
	if err = os.Link(f.Name(), t.path); errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func (t *tokenFile) token() string {
	// Opening a pipe or a device could wait without end.
	if info, err := os.Stat(t.path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(t.path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxToken+1))
	if err != nil || len(data) > maxToken {
		return ""
	}
	text := strings.TrimSpace(string(data))
	// A short token is a broken rotation, not a credential.
	if len(text) < 16 {
		return ""
	}
	return text
}

func run() error {
	env := func(name, fallback string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return fallback
	}
	host, _ := os.Hostname()
	pool := flag.String("pool", os.Getenv("TESSORA_POOL"), "worker pool that this sidecar serves")
	instance := flag.String("instance", env("TESSORA_INSTANCE", runtime.InstanceName(host)), "name of this Runtime instance, by default the host name")
	listen := flag.String("listen", "127.0.0.1:7410", "local REST listener: host:port, or unix:/path")
	probes := flag.String("probe", env("TESSORA_RUNTIME_PROBE", probeAddress), "loopback listener of the live and ready probes")
	tokenPath := flag.String("token", "/var/run/tessora/token", "bearer token file shared with the worker")
	spool := flag.String("spool", "/var/lib/tessora/spool", "directory for results that the broker has not acknowledged")
	slots := flag.Int("slots", 1, "most tasks in hand at once")
	drain := flag.Int("drain-seconds", 30, "time for work in hand to finish at shutdown, at most 60")
	labBroker := flag.String("lab-broker", "", "lab only: broker URL, with the pool as user and -lab-session as password")
	labSession := flag.String("lab-session", "", "lab only: file with the pool's broker password")
	agent := flag.String("agent", "", "lab only: name of an agent worker. The sidecar then only forwards its claim and complete, in place of -pool")
	flag.Parse()
	if flag.NArg() != 0 || *drain < 1 || *drain > 60 {
		return errors.New("invalid arguments")
	}
	// The broker user is the pool, or the agent that takes its place.
	user := *pool
	if *agent != "" {
		if *pool != "" || *labBroker == "" {
			return errors.New("-agent needs -lab-broker and no -pool")
		}
		user = *agent
	}
	scope, err := workload.FromEnv()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var nc *nats.Conn
	if *labBroker != "" {
		password, e := os.ReadFile(*labSession)
		if e != nil || len(password) == 0 {
			return errors.New("missing lab session")
		}
		nc, err = workload.ConnectBroker(*labBroker, nats.UserInfo(user, strings.TrimSpace(string(password))), nats.CustomInboxPrefix("_INBOX."+user), nats.RetryOnFailedConnect(true))
	} else {
		// The certificate names the role worker-<pool>. It is mounted into
		// the sidecar container only.
		cfg, e := scope.Identity("worker-" + *pool)
		if e != nil {
			return e
		}
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, cfg.Certificates[0].Leaf.NotAfter.Add(-time.Minute))
		defer stop()
		nc, err = workload.Connect(cfg)
	}
	if err != nil {
		return err
	}
	defer nc.Close()
	token := &tokenFile{path: *tokenPath}
	if *agent != "" {
		relay := runtime.AgentRelay{NC: nc, Tenant: scope.Tenant, Namespace: scope.Namespace, Agent: *agent, Instance: *instance, Token: token.token}
		return serveRelay(ctx, cancel, relay, token, *listen, *probes)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(*spool, 0700); err != nil {
		return err
	}
	rt, err := runtime.New(runtime.Options{NC: nc, JS: js, Tenant: scope.Tenant, Namespace: scope.Namespace, Pool: *pool, Instance: *instance,
		Mode: "sidecar", Version: version, Slots: *slots, Spool: runtime.Dir(*spool), DrainTime: time.Duration(*drain) * time.Second})
	if err != nil {
		return err
	}
	if err = token.create(); err != nil {
		return err
	}
	local, health, err := listeners(*listen, *probes)
	if err != nil {
		return err
	}
	// A long poll of next lasts up to 30 seconds, so there is no write limit.
	api := &http.Server{Handler: runtime.Local{Runtime: rt, Token: token.token}.Handler(), ReadHeaderTimeout: 5 * time.Second}
	probe := &http.Server{Handler: rt.Probes(), ReadHeaderTimeout: 2 * time.Second}
	failed := make(chan error, 2)
	go func() { failed <- api.Serve(local) }()
	go func() { failed <- probe.Serve(health) }()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		// The first signal starts the drain. The second ends the wait.
		<-signals
		slog.Info("draining")
		rt.Drain()
		<-signals
		cancel()
	}()
	done := make(chan error, 1)
	go func() { done <- rt.Run(ctx) }()
	slog.Info("runtime sidecar started", "pool", *pool, "instance", *instance)
	select {
	case err = <-done:
	case err = <-failed:
		cancel()
	}
	stop, end := context.WithTimeout(context.Background(), 2*time.Second)
	defer end()
	_ = api.Shutdown(stop)
	_ = probe.Shutdown(stop)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// listeners opens the local REST listener and the probe listener.
func listeners(listen, probes string) (local, health net.Listener, err error) {
	network, address := "tcp", listen
	path, socket := strings.CutPrefix(listen, "unix:")
	if socket {
		network, address = "unix", path
	} else if !loopback(address) {
		return nil, nil, errors.New("the local listener must be a loopback address or a Unix socket")
	}
	if !loopback(probes) {
		return nil, nil, errors.New("the probe listener must be a loopback address")
	}
	// The probe listener comes first: when it cannot open, nothing at the
	// socket path has been touched.
	if health, err = net.Listen("tcp", probes); err != nil {
		return nil, nil, err
	}
	if socket {
		err = clearSocket(path)
	}
	if err == nil {
		local, err = net.Listen(network, address)
	}
	if err != nil {
		return nil, nil, errors.Join(err, health.Close())
	}
	return local, health, nil
}

// clearSocket removes a socket at path that refuses a connection, as one
// that an earlier start left does. A file of another kind is not the
// sidecar's to remove, and neither is a socket that answers or that this
// process cannot try.
func clearSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("the path of the local listener holds a file that is not a socket")
	}
	c, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		return errors.Join(errors.New("the socket of the local listener is in use"), c.Close())
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}
	return os.Remove(path)
}

// serveRelay runs the sidecar of an agent worker until a signal arrives.
func serveRelay(ctx context.Context, cancel context.CancelFunc, relay runtime.AgentRelay, token *tokenFile, listen, probes string) error {
	if err := token.create(); err != nil {
		return err
	}
	local, health, err := listeners(listen, probes)
	if err != nil {
		return err
	}
	api := &http.Server{Handler: relay.Handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second}
	probe := &http.Server{Handler: relay.Probes(), ReadHeaderTimeout: 2 * time.Second}
	failed := make(chan error, 3)
	go func() { failed <- api.Serve(local) }()
	go func() { failed <- probe.Serve(health) }()
	go func() { failed <- relay.Wait(ctx) }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()
	slog.Info("agent relay started", "agent", relay.Agent, "instance", relay.Instance)
	err = <-failed
	cancel()
	stop, end := context.WithTimeout(context.Background(), 2*time.Second)
	defer end()
	_ = api.Shutdown(stop)
	_ = probe.Shutdown(stop)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
