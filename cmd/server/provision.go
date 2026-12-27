package main

import (
	"crypto/rand"
	"example.com/tessora/examples/packs"
	"fmt"
	"log"
	"os"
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
		config += fmt.Sprintf(` {user: %[1]s, password: "%[2]s", permissions: {
 publish: ["$JS.API.CONSUMER.INFO.WORK.work-acme-%[1]s", "$JS.API.CONSUMER.MSG.NEXT.WORK.work-acme-%[1]s", "$JS.ACK.WORK.work-acme-%[1]s.>", "evt.v1.acme.%[1]s.result"]
 subscribe: ["_INBOX.%[1]s.>"]
 }}
`, name, token)
	}
	write("/broker/nats.conf", config+"]\n}\n")
}
