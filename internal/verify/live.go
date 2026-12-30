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
	// Both also ran the Bridge and fork harness of internal/shadow, retired by
	// the owner. A run without it would claim more than it observed.
	if name == "integration" || name == "histories" {
		blocked("driver_retired")
	}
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
			if strings.Contains(line, "--- SKIP:") {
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
		summary["status"] = "PASS"
	}
	if name == "authority" {
		schemas(f, ev)
		ev["phase"] = "isolated"
		ev["case"] = name
	}
	base := []string{"--- PASS: TestProfile (", "rollback + install, 55 forced RLS tables, 479 column grants and 10 role switches", "changed tenant or namespace saw zero cases", "storage 35", "C398–400", "C401–403", "C404–409", "C410–412", "C413", "C426–427", "C428–429", "C432", "C433", "rollback=false", "rollback=true"}
	run("m2.sh", "", nil, base)
	if name == "database" {
		return
	}
	run("m2.sh", "revoked", nil, []string{"--- PASS: TestProfile (", "C434–435", "scripted reference history sha256:", "blockedmail operations=3 approvals=0 mail=0 lookups=0", "holds={0 0 0}"})
}

// Retain only the harness's bounded, typed log fields. Neither a schedule
// timestamp nor a scripted reference hash is a measured service outcome.
var (
	reference        = regexp.MustCompile(`(?m)scripted reference history (sha256:[0-9a-f]{64})$`)
	deliveryCounters = regexp.MustCompile(`(?:approved|blockedmail) (operations=\d+ approvals=\d+ mail=\d+ lookups=\d+)\b`)
	budgetCounters   = regexp.MustCompile(`research (reads=\d+ settled=\{\d+ \d+ \d+\} holds=\{\d+ \d+ \d+\}) `)
)

func oneObservation(re *regexp.Regexp, log string) string {
	m := re.FindAllStringSubmatch(log, 2)
	if len(m) == 0 {
		blocked("missing_observation")
	}
	require(len(m) == 1, "duplicate_observation")
	return m[0][1]
}
