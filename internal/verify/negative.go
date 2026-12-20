package verify

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// negativeContext contains reset dependencies only. The validator cannot
// see the case ID, expected phase, expected pointer or mutation description.
type negativeContext struct {
	files
	keys                   map[string]object
	profile, kind, control string
}

func violation(phase, ptr string) (string, string) {
	if ptr == "" {
		return "", ""
	}
	return phase, ptr
}

func (c negativeContext) reject(i object) (string, string) {
	switch c.profile {
	case "engineering/":
		return violation("semantic", semantic(c.files, c.kind, i))
	case "registry/", "dynamic/", "integrity/":
		return violation("semantic", c.extension(i))
	case frozen:
		return c.core(i)
	}
	num := func(k string) float64 { return i[k].(float64) }
	price := func(input, output float64) float64 {
		p := c.obj("fixtures/price.json")
		return input*p["inputRate"].(float64) + output*p["outputRate"].(float64) + p["fixed"].(float64)
	}
	switch c.kind {
	case "workflow":
		return violation("compile", c.workflow(i))
	case "decision-table":
		next := i["minimum"]
		for n, raw := range i["rules"].([]any) {
			rule := raw.(object)
			if rule["lower"] != next {
				return "compile", fmt.Sprintf("/rules/%d/lower", n)
			}
			next = rule["upper"]
		}
	case "decision-input":
		if i["unit"] != c.obj("fixtures/decision-table.json")["unit"] {
			return "evaluate", "/unit"
		}
	case "tool-proposal":
		for _, tool := range c.obj("fixtures/agent.json")["tools"].(object) {
			if tool == i["tool"] {
				return "", ""
			}
		}
		return "authorize", "/tool"
	case "reservation":
		if price(num("inputCap"), num("outputCap")) != num("microUSD") {
			return "budget", "/microUSD"
		}
	case "observation":
		if price(num("inputTokens"), num("outputTokens")) != num("cost") {
			return "budget", "/cost"
		}
	case "budget":
		for _, k := range []string{"tokens", "microUSD", "calls"} {
			if i["reserved"].(object)[k].(float64)+i["spent"].(object)[k].(float64) > i["limits"].(object)[k].(float64) {
				return "budget", "/reserved/" + k
			}
		}
	case "checkpoint":
		if num("next") != num("through")+1 {
			return "replay", "/next"
		}
	case "signed-assertion":
		if !detached(i, c.keys["demo-assertion"], time.Date(2026, 12, 19, 0, 0, 21, 0, time.UTC)) {
			return "trust", "/jws"
		}
	case "release":
		if i["author"] == i["publisher"] {
			return "publish", "/publisher"
		}
	case "task-command":
		if i["target"] != c.obj("fixtures/task.json")["target"] {
			return "authorize", "/target"
		}
	case "context":
		if i["classification"] != "internal" && i["classification"] != "public" {
			return "authorize", "/classification"
		}
		var total float64
		for _, item := range i["items"].([]any) {
			total += item.(object)["tokens"].(float64)
		}
		if total != num("totalTokens") {
			return "context", "/totalTokens"
		}
	case "budget-profile":
		parent := c.obj("fixtures/parent-profile.json")
		if i["parentProfile"] != hash(parent) {
			return "budget", "/parentProfile"
		}
		for _, k := range []string{"tokens", "microUSD", "calls"} {
			if i["limits"].(object)[k].(float64) > parent["limits"].(object)[k].(float64) {
				return "budget", "/limits/" + k
			}
		}
	case "usage-review":
		if i["reviewer"] == i["approver"] {
			return "authorize", "/approver"
		}
	case "delegation-proof":
		if i["principal"] == i["delegate"] {
			return "semantic", "/delegate"
		}
	case "liability":
		if num("actualTokens") <= num("heldTokens") && num("actualMicroUSD") <= num("heldMicroUSD") {
			return "semantic", "/actualMicroUSD"
		}
	case "case-view":
		if num("appliedSeq") > num("lastSeq") {
			return "semantic", "/appliedSeq"
		}
	default:
		require(false, "unsupported_validator")
	}
	return "", ""
}

func (c negativeContext) core(i object) (string, string) {
	const examples = frozen + "examples/"
	switch c.kind {
	case "runtime-rpc", "runtime-reply":
		if !detached(i, c.keys["test-"+c.kind], time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
			return "trust", "/jws"
		}
		if c.kind == "runtime-reply" && pointer(i, "/payload/body/protocol/offerDigest") != hash(c.get(examples+"protocol-offer.json")) {
			return "semantic", "/payload/body/protocol/offerDigest"
		}
	case "worker-set":
		if i["maxTotalConcurrency"].(float64) > i["maxInstances"].(float64)*i["slotsPerInstance"].(float64) {
			return "admission", "/maxTotalConcurrency"
		}
	case "signed-release":
		payload := i["payload"].(object)
		for key := range payload["capabilities"].(object) {
			if payload["policies"].(object)[key] == nil {
				return "semantic", "/payload/policies/" + key
			}
		}
	case "confirmation":
		if i["operationKey"] != c.obj(examples + "adoption-evidence.json")["operationKey"] {
			return "semantic", "/operationKey"
		}
	case "adoption-command":
		if i["output"] != c.obj(examples + "adoption-evidence.json")["output"] {
			return "state", "/output"
		}
	case "intervention-schedule":
		for n, row := range i["steps"].([]any) {
			ref := row.(object)["payloadRef"].(string)
			key, ok := strings.CutPrefix(ref, "#/payloads/")
			if !ok || i["payloads"].(object)[key] == nil {
				return "semantic", fmt.Sprintf("/steps/%d/payloadRef", n)
			}
		}
	default:
		require(false, "unsupported_validator")
	}
	return "", ""
}

func (c negativeContext) extension(i object) string {
	switch c.kind {
	case "bundle":
		if i["publisher"] == i["author"] {
			return "/publisher"
		}
		entries := map[string]bool{}
		for _, e := range i["entries"].([]any) {
			entries[hash(e)] = true
		}
		for _, r := range i["roots"].([]any) {
			if !entries[r.(string)] {
				return "/roots"
			}
		}
	case "binding":
		if i["timeoutSeconds"].(float64) > c.obj(registry + "capability.json")["timeoutSeconds"].(float64) {
			return "/timeoutSeconds"
		}
	case "exposure":
		if i["loss"] != "exact" {
			return "/loss"
		}
	case "projection":
		if !slices.Contains(c.obj(registry + "exposure.json")["views"].([]any), i["view"]) {
			return "/view"
		}
	case "capability":
		if i["effect"] == "protected" && i["replay"] == "safe" {
			return "/effect"
		}
	case "delegation":
		if !narrower(c.obj(dynamic+"boundary.json"), i["child"].(object)) {
			return "/child"
		}
	case "plan":
		nodes := i["nodes"].([]any)
		if invalidGraph(nodes) != "" {
			return "/nodes"
		}
		cap := c.obj(registry + "capability.json")
		for _, raw := range nodes {
			n := raw.(object)
			if n["capability"] != hash(cap) || n["effect"] != cap["effect"] {
				return "/nodes"
			}
		}
	case "revision":
		prior := c.obj(dynamic + "plan.json")
		if pointer(i, "/plan/parent") != hash(prior) || prior["version"] != i["expected"] {
			return "/plan"
		}
	case "dispatch":
		if i["caseId"] != c.obj(integrity + "host-receipt.json")["caseId"] {
			return "/caseId"
		}
	case "child-admit":
		if pointer(i, "/delegated/parent") != hash(c.obj(dynamic+"admission.json")) {
			return "/delegated"
		}
	case "reserve":
		if pointer(i, "/attribution/leaf") != c.obj(integrity + "host-receipt.json")["budget"] {
			return "/attribution"
		}
	case "schedule-create":
		if !timestamp(i["ends"]).After(timestamp(i["starts"])) {
			return "/ends"
		}
	default:
		require(false, "unsupported_validator")
	}
	return ""
}

func narrower(parent, child object) bool {
	for _, k := range []string{"tenant", "namespace", "principal", "owner", "policy", "scopeGeneration", "policyVersion"} {
		if child[k] != parent[k] {
			return false
		}
	}
	for _, k := range []string{"permissions", "capabilities", "effects", "destinations"} {
		for _, v := range child[k].([]any) {
			if !slices.Contains(parent[k].([]any), v) {
				return false
			}
		}
	}
	for k, v := range child["limits"].(object) {
		limit, ok := parent["limits"].(object)[k].(float64)
		if !ok || v.(float64) > limit {
			return false
		}
	}
	for _, k := range []string{"canDelegate", "canSchedule"} {
		if child[k] == true && parent[k] != true {
			return false
		}
	}
	levels := []any{"public", "internal", "confidential", "restricted"}
	level := slices.Index(levels, child["classification"])
	return level >= 0 && level <= slices.Index(levels, parent["classification"]) && !timestamp(child["expires"]).After(timestamp(parent["expires"]))
}
