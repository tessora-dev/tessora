package verify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Local development only. The caller opts into the trusted build checkout.
// No executable, connection string or flag is selected by an edition file.
func liveSuite(name string, o options, f files, ev object) {
	if o.driver == "" {
		blocked(map[string]string{"database": "database_driver_unavailable", "authority": "authority_driver_unavailable", "integration": "sandbox_driver_unavailable"}[name])
	}
	if o.driver != "docker-local" {
		blocked("isolated_driver_required")
	}
	require(digest(f["SHA256SUMS"]) == manifestPin && manifest(f, "") == 1297, "edition_manifest")
	_, source, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(source) {
		blocked("checkout_required")
	}
	checkout := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	if _, err := os.Stat(filepath.Join(checkout, "go.mod")); err != nil {
		blocked("checkout_required")
	}
	root, err := filepath.Abs(o.root)
	if err != nil {
		blocked("root_required")
	}
	for _, tool := range []string{"docker", "go", "openssl"} {
		if _, err := exec.LookPath(tool); err != nil {
			blocked("missing_" + tool)
		}
	}
	if name == "integration" || name == "histories" {
		if _, err := exec.LookPath("nats-server"); err != nil {
			blocked("missing_broker")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").Run() != nil {
		blocked("docker_unavailable")
	}
	ev["version"] = verifierVersion
	ev["phase"] = "isolated"
	ev["driver"] = o.driver
	ev["clock"] = time.Now().UTC().Format(time.RFC3339)
	ev["seed"] = nil // No driver accepts a random seed.
	ev["projectionClock"] = "fixture schedule"

	var runs []object
	run := func(script, schedule string, args, markers []string) {
		path := filepath.Join(checkout, "tests", script)
		source, err := os.ReadFile(path)
		if err != nil {
			blocked("driver_unavailable")
		}
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = checkout
		for _, key := range []string{"PATH", "HOME", "TMPDIR", "GOCACHE", "GOPATH", "GOMODCACHE", "DOCKER_HOST", "DOCKER_CONTEXT", "TESSORA_TEST_CHROME"} {
			if value, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
		cmd.Env = append(cmd.Env, "TESSORA_RESEARCH="+schedule, "TESSORA_VERIFY_ROOT="+root, "GOPROXY=off", "GOWORK=off")
		raw, e := cmd.CombinedOutput()
		log := string(raw)
		summary := object{"driver": script, "scriptSHA256": digest(source), "scenario": schedule, "outputSHA256": digest(raw), "required": markers}
		runs = append(runs, summary)
		ev["runs"] = runs
		// Only project fixed harness assertions and SQLSTATEs into evidence.
		re := regexp.MustCompile(`(?:pg_blocking_pids\([0-9]+\) includes [0-9]+ rollback=(?:true|false)|storage [0-9]{2} [a-z_0-9]+ [a-z_0-9]+ [^\n]{1,80} [0-9A-Z]{5}\b|(?:history=|\b)(?:sha256:)[a-f0-9]{64})`)
		summary["observations"] = re.FindAllString(log, 200)
		if ctx.Err() != nil {
			panic(result{3, "driver_timeout"})
		}
		if e != nil {
			if strings.Contains(log, "--- FAIL:") {
				require(false, "driver_assertion")
			}
			panic(result{3, "driver_failure"})
		}
		for _, line := range strings.Split(log, "\n") {
			if strings.Contains(line, "--- SKIP:") && !strings.Contains(line, "--- SKIP: TestJoinProcess (") && !strings.Contains(line, "--- SKIP: TestResultProcess (") {
				blocked("mandatory_skip")
			}
		}
		for _, m := range markers {
			if !strings.Contains(log, m) {
				blocked("missing_observation")
			}
		}
		if script == "m2.sh" && schedule != "" {
			summary["scriptedProjection"] = oneObservation(reference, log)
			summary["measuredCounters"] = []string{oneObservation(deliveryCounters, log), oneObservation(budgetCounters, log)}
		}
		if script == "shadow.sh" {
			summary["bridgeResponses"] = bridgeObservations(log)
		}
		summary["status"] = "PASS"
	}
	if name == "authority" {
		schemas(f, ev)
		ev["phase"] = "isolated"
		ev["case"] = name
	}
	base := []string{"--- PASS: TestProfile (", "rollback + install, 55 forced RLS tables, 479 column grants and 10 role switches", "changed tenant or namespace saw zero cases", "storage 35", "C398–400", "C401–403", "C404–409", "C410–412", "C413", "C426–427", "C428–429", "C432", "C433", "rollback=false", "rollback=true"}
	if name != "histories" {
		run("m2.sh", "", nil, base)
	}
	if name == "database" {
		return
	}
	run("m2.sh", "revoked", nil, []string{"--- PASS: TestProfile (", "C434–435", "scripted reference history sha256:", "blockedmail operations=3 approvals=0 mail=0 lookups=0", "holds={0 0 0}"})
	if name == "authority" {
		return
	}
	run("m2.sh", "approved", nil, []string{"--- PASS: TestProfile (", "scripted reference history sha256:", "scoped send and reconciliation trace sha256:", "approved operations=4 approvals=1 mail=1 lookups=1", "settled={210 285 3} holds={0 0 0}"})
	bridge := []string{"--- PASS: TestBridgeGolden ("}
	if name == "histories" {
		run("shadow.sh", "", []string{"-run", "^TestBridgeGolden$"}, bridge)
		observed, scripted := 0, 0
		for _, r := range runs {
			if rows, ok := r["bridgeResponses"].([]string); ok {
				observed += len(rows)
			}
			if _, ok := r["scriptedProjection"]; ok {
				scripted++
			}
		}
		ev["observedHistories"], ev["scriptedHistories"] = observed, scripted
		return
	}
	run("shadow.sh", "", nil, append(bridge, "--- PASS: TestBridge (", "--- PASS: TestBridgeGolden/life", "--- PASS: TestBridgeGolden/lost", "--- PASS: TestBridgeGolden/refused", "--- PASS: TestBridgeDrain (", "--- PASS: TestForkSchedules (", "--- PASS: TestProviderLoss (", "--- PASS: TestExecution (", "C423", "C424 second delivery", "C425"))
	tests := "T23|T24|T25|T29|ShipmentProfile|ProviderCommitCrash"
	required := []string{"--- PASS: TestT23 (", "--- PASS: TestT24 (", "--- PASS: TestT25 (", "--- PASS: TestT29 (", "--- PASS: TestShipmentProfile (", "--- PASS: TestProviderCommitCrash ("}
	if o.candidate != "" {
		tests += "|RouteParity"
		required = append(required, "--- PASS: TestRouteParity (")
	}
	run("integration.sh", "", []string{"-v", "-run", "^Test(" + tests + ")$"}, required)
}

// Retain only the harness's bounded, typed log fields. Neither a schedule
// timestamp nor a scripted reference hash is a measured service outcome.
var (
	reference        = regexp.MustCompile(`(?m)scripted reference history (sha256:[0-9a-f]{64})$`)
	deliveryCounters = regexp.MustCompile(`(?:approved|blockedmail) (operations=\d+ approvals=\d+ mail=\d+ lookups=\d+)\b`)
	budgetCounters   = regexp.MustCompile(`research (reads=\d+ settled=\{\d+ \d+ \d+\} holds=\{\d+ \d+ \d+\}) `)
	bridgeRow        = regexp.MustCompile(`(?m)observed Bridge ((life|lost|refused) rows=[1-9]\d* history=sha256:[0-9a-f]{64} tail=sha256:[0-9a-f]{64})$`)
)

func oneObservation(re *regexp.Regexp, log string) string {
	m := re.FindAllStringSubmatch(log, 2)
	if len(m) == 0 {
		blocked("missing_observation")
	}
	require(len(m) == 1, "duplicate_observation")
	return m[0][1]
}

func bridgeObservations(log string) []string {
	var rows []string
	seen := map[string]bool{}
	for _, match := range bridgeRow.FindAllStringSubmatch(log, 4) {
		require(!seen[match[2]], "duplicate_observation")
		seen[match[2]] = true
		rows = append(rows, match[1])
	}
	if !seen["life"] || !seen["lost"] || !seen["refused"] {
		blocked("missing_observation")
	}
	return rows
}
