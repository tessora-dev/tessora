package main

import (
	"crypto/rand"
	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/runtime"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
)

// Each volume is mounted only where needed. Development secrets survive
// restarts, and disappear with the disposable Compose volumes.
func provision() {
	write := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0444); err != nil {
			log.Fatal(err)
		}
	}
	get := func(name string) string {
		path := "/server/" + name
		if _, err := os.Stat(path); os.IsNotExist(err) {
			write(path, rand.Text())
		}
		return secret(name)
	}
	write("/dbinit/scheduler", get("db"))
	if _, err := os.Stat("/dbinit/admin"); os.IsNotExist(err) {
		write("/dbinit/admin", rand.Text())
	}
	get("user")
	get("shipment")
	get("agent1")
	get("agent2")
	// One credential for each outside system that may answer a wait.
	if roles := os.Getenv("TESSORA_REPLY_ROLES"); roles != "" {
		for _, role := range strings.Split(roles, ",") {
			if !replyRole.MatchString(role) {
				log.Fatal("invalid reply role")
			}
			get("reply-" + role)
		}
	}
	write("/objects/s3.json", fmt.Sprintf(`{"identities":[{"name":"broker","credentials":[{"accessKey":"tessora","secretKey":"%s"}],"actions":["Admin","Read","Write","List"]}]}`, get("s3")))
	config := fmt.Sprintf(`listen: "127.0.0.1:4222"
jetstream {store_dir: "/data"}
authorization {
 users: [
 {user: scheduler, password: "%s"}
`, get("broker"))
	pack, err := packs.Load(os.Getenv("TESSORA_DOMAIN_PACK"))
	if err != nil {
		log.Fatal(err)
	}
	for _, name := range pack.Pools() {
		token := get(name)
		write("/"+name+"/session", token)
		// The last entry of each list is the Runtime protocol of ADR 005: a
		// pool sends requests under its own name and reads its own replies.
		config += fmt.Sprintf(` {user: %[1]s, password: "%[2]s", permissions: {
 publish: ["$JS.API.CONSUMER.INFO.WORK.work-acme-%[1]s", "$JS.API.CONSUMER.MSG.NEXT.WORK.work-acme-%[1]s", "$JS.ACK.WORK.work-acme-%[1]s.>", "evt.v1.acme.%[1]s.result", "ts.v1.acme.lab.runtime.%[1]s.*.*.rpc.*"]
 subscribe: ["_INBOX.%[1]s.>", "ts.v1.acme.lab.runtime.%[1]s.*.*.reply.*", "ts.v1.acme.lab.runtime.%[1]s.desired"]
 }}
`, name, token)
	}
	// An agent worker's sidecar forwards two commands of the Runtime protocol
	// and reads their replies. It has no stream of its own.
	for _, name := range []string{"agent1", "agent2"} {
		if slices.Contains(pack.Pools(), name) {
			log.Fatal("an agent and a pool share a name")
		}
		publish, subscribe := runtime.AgentSubjects("acme", "lab", name)
		config += fmt.Sprintf(` {user: %s, password: "%s", permissions: {
 publish: ["%s"]
 subscribe: ["%s"]
 }}
`, name, get(name), strings.Join(publish, `", "`), strings.Join(subscribe, `", "`))
	}
	write("/broker/nats.conf", config+"]\n}\n")
}
