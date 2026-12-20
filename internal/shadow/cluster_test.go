package shadow

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/native"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func secret() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func cluster(t *testing.T, x *Execution) (*nats.Conn, *nats.Conn, string, []native.Channel, []jetstream.Consumer) {
	t.Helper()
	channels, e := x.Channels("count", "cpu")
	check(t, e)
	var ports []string
	var listeners []net.Listener
	for range 6 {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		check(t, e)
		ports = append(ports, l.Addr().String())
		listeners = append(listeners, l)
	}
	for _, l := range listeners {
		l.Close()
	}
	admin, worker := secret(), secret()
	url := "nats://controller:" + admin + "@" + ports[0]
	var routes []string
	for _, p := range ports[3:] {
		routes = append(routes, "nats://"+p)
	}
	var allowed []string
	for _, op := range []string{"renew", "sync", "claim", "call_read", "call_update", "cancel_ack"} {
		allowed = append(allowed, x.Runtime()+".rpc."+op)
	}
	for _, c := range []native.Channel{channels[0], channels[3]} {
		allowed = append(allowed, c.Next(), c.AckPrefix()+">")
	}
	allowed = append(allowed, x.Result())
	for i := range 3 {
		dir := t.TempDir()
		config := fmt.Sprintf(`listen: "%s"
server_name: node%d
jetstream {store_dir: "%s"}
cluster {name: isolated, listen: "%s", routes: %s}
authorization { users: [
 {user: controller, password: "%s"},
 {user: runtime, password: "%s", permissions: { publish: %s, subscribe: ["%s.reply.*","private.scount.>"] }}
] }`, ports[i], i, dir, ports[3+i], jsonBytes(routes), admin, worker, jsonBytesCanonical(allowed), x.Runtime())
		check(t, os.WriteFile(dir+"/test.conf", []byte(config), 0600))
		if msg, e := exec.Command("nats-server", "-t", "-c", dir+"/test.conf").CombinedOutput(); e != nil {
			t.Fatal(strings.ReplaceAll(strings.ReplaceAll(string(msg), admin, "hidden"), worker, "hidden"))
		}
		cmd := exec.Command("nats-server", "-c", dir+"/test.conf")
		log, e := os.Create(dir + "/server.log")
		check(t, e)
		cmd.Stderr = log
		check(t, cmd.Start())
		log.Close()
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	}
	var nc *nats.Conn
	for range 100 {
		nc, e = nats.Connect(url, nats.NoReconnect())
		if e == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if e != nil {
		t.Fatal("cluster startup")
	}
	t.Cleanup(nc.Close)
	ctx := t.Context()
	js, e := jetstream.New(nc)
	check(t, e)
	for range 100 {
		c, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		_, e = js.AccountInfo(c)
		cancel()
		if e == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	check(t, e)
	controller := *x.Simulation
	controller.DB = connect(t, "PUBLISHER", "execution")
	record := func(m native.Mapping) error {
		return controller.transact(ctx, func(tx *transaction) error {
			_, e := tx.Exec(ctx, "insert into broker_names values('company','demo',$1,$2,$3) on conflict do nothing", m.Name, m.Hash, jsonBytes(m.Preimage))
			if e != nil {
				return e
			}
			var ok bool
			if e = tx.row("select full_hash=$2 and preimage=$3::jsonb from broker_names where short_name=$1", m.Name, m.Hash, jsonBytes(m.Preimage)).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return native.Denied
			}
			return nil
		})
	}
	var consumers []jetstream.Consumer
	for _, c := range channels {
		var sub jetstream.Consumer
		until := time.Now().Add(30 * time.Second)
		for time.Now().Before(until) {
			sub, e = c.Provision(ctx, js, 2, record)
			if e == nil || e == native.Denied {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		check(t, e)
		consumers = append(consumers, sub)
	}
	bad := channels[0].Stream
	bad.Preimage = "collision"
	if record(bad) == nil {
		t.Fatal("collision")
	}
	check(t, controller.transact(ctx, func(tx *transaction) error {
		return tx.one("insert into broker_sessions values('company','demo','scount','key1',$1,'READY',$2,2)", channels[3].Consumer.Name, x.Now.Add(time.Minute))
	}))
	violations := make(chan error, 10)
	runtime, e := nats.Connect("nats://"+ports[1], nats.UserInfo("runtime", worker), nats.CustomInboxPrefix("private.scount"), nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, e error) { violations <- e }))
	check(t, e)
	t.Cleanup(runtime.Close)
	for _, s := range []string{"ts.v1.company.other.result.worker.count.scount", x.Runtime() + ".reply.forged", "$JS.API.STREAM.DELETE." + channels[0].Stream.Name} {
		watch, e := nc.SubscribeSync(s)
		check(t, e)
		check(t, nc.Flush())
		check(t, runtime.Publish(s, []byte("{}")))
		check(t, runtime.Flush())
		select {
		case v := <-violations:
			if !strings.Contains(v.Error(), "Permissions Violation") {
				t.Fatal(v)
			}
		case <-time.After(time.Second):
			t.Fatal("ACL allowed", s)
		}
		if _, e = watch.NextMsg(50 * time.Millisecond); e != nats.ErrTimeout {
			t.Fatal("unauthorized delivery")
		}
		watch.Unsubscribe()
	}
	t.Log("C425 foreign namespace, forged reply and administration denied")
	return nc, runtime, url, channels, consumers
}
