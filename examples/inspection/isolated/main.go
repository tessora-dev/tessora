// Standalone Linux task. No SDK, database or broker dependencies.
package main

import (
	"encoding/json"
	"net"
	"os"
	"strings"
	"time"
)

func main() {
	var in struct {
		Asset  string
		Defect bool
	}
	if json.NewDecoder(os.Stdin).Decode(&in) != nil || in.Asset == "" {
		os.Exit(1)
	}
	if os.Geteuid() != 65534 || os.Getegid() != 65534 {
		os.Exit(2)
	}
	for _, k := range []string{"SESSION", "TESSORA_PACK_SESSION_FILE", "TESSORA_TEST_DATABASE", "DOCKER_HOST", "HTTP_PROXY"} {
		if os.Getenv(k) != "" {
			os.Exit(3)
		}
	}
	if _, err := os.Stat("/var/run/docker.sock"); !os.IsNotExist(err) {
		os.Exit(4)
	}
	if os.WriteFile("/write-test", []byte("x"), 0600) == nil {
		os.Exit(5)
	}
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		os.Exit(6)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		os.Exit(7)
	}
	for _, s := range []string{"CapEff:\t0000000000000000", "NoNewPrivs:\t1", "Seccomp:\t2"} {
		if !strings.Contains(string(status), s) {
			os.Exit(8)
		}
	}
	if in.Asset == "exit" {
		os.Stdout.Write([]byte(`{"asset":"exit","hold":true}`))
		os.Exit(9)
	}
	if in.Asset == "slow" {
		time.Sleep(60 * time.Second)
	}
	if in.Asset == "overflow" {
		os.Stdout.Write(make([]byte, 70000))
		return
	}
	if json.NewEncoder(os.Stdout).Encode(map[string]any{"asset": in.Asset, "hold": in.Defect}) != nil {
		os.Exit(9)
	}
}
