package verify

import "fmt"

func chain(rows []any, linked bool) string {
	var prev any
	for i, v := range rows {
		row := v.(object)
		require(row["seq"] == float64(i+1), "sequence")
		if linked {
			link, ok := row["previous"]
			require(ok && link == prev, "broken_link")
		}
		prev = hash(row)
	}
	require(prev != nil, "empty_history")
	return prev.(string)
}

func histories(f files, ev object, o options) bool {
	// Only the two history inputs can differ. All other checks and live
	// scenarios use the authenticated distribution directly.
	inputs := f
	if o.candidate != "" {
		inputs = o.candidateInputs
		candidateControl(f, inputs, ev)
	} else if o.historyProfile != "" {
		require(o.correction == "", "profile_conflict")
		inputs = profileInputs(f, readTree(o.historyProfile), ev)
	}
	n, count := 0, 0
	for _, p := range append(profiles, frozen) {
		for _, v := range inputs.list(p + "acceptance/golden-matrix.json") {
			g := v.(object)
			var rows []any
			var tail any
			var checked bool
			switch p {
			case "", frozen:
				name, key := "history", "historyDigest"
				if p == frozen {
					name, key = "file", "digest"
				}
				ev["case"] = g[name]
				rows = f.list(p + g[name].(string))
				checked = hash(rows) == g[key] && hash(inputs.get(p+g["schedule"].(string))) == g["scheduleDigest"]
				tail = g["lastHash"]
			default:
				ev["case"] = p + g["path"].(string)
				trial := f.obj(p + g["path"].(string))
				rows = trial["history"].([]any)
				tail = g["tail"]
				checked = hash(trial) == g["digest"]
				if p == "engineering/" {
					j := 0
					for i, item := range trial["schedule"].([]any) {
						step := item.(object)
						require(step["order"] == float64(i+1), "step_order")
						if step["expected"] == "lost" || step["expected"] == "replay" {
							continue
						}
						require(j < len(rows), "missing_projection")
						row := rows[j].(object)
						require(row["input"] == hash(step["input"]) && row["at"] == step["at"] && row["kind"] == step["expected"], "projection")
						j++
					}
					require(j == len(rows), "extra_projection")
				}
			}
			last := chain(rows, p != frozen)
			require(float64(len(rows)) == g["rows"] && (p == frozen || tail == last), "tail_or_count")
			require(checked, "history_commitment")
			n++
			count += len(rows)
		}
	}
	ev["case"] = "bridge"
	for _, trial := range f.list(frozen + "bridge/goldens.json") {
		g := trial.(object)
		rows := g["history"].([]any)
		chain(rows, true)
		require(hash(rows) == g["digest"], "bridge_history")
		n++
		count += len(rows)
	}
	require(n == 68 && count == 936, "matrix_count")
	ev["trials"] = n
	ev["rows"] = count
	replayEngineering(f, ev)
	replayProfiles(f, ev)
	ev["replay"] = "PARTIAL"
	research(f, ev)
	require(manifest(f, "") == 1297 && digest(f["SHA256SUMS"]) == manifestPin, "edition_manifest")
	replayReviews(f, ev, o.apps)
	matched := replayInterventions(inputs, ev, o.correction)
	if o.candidate != "" {
		ev["candidateSimulations"] = ev["frozenSimulations"]
		delete(ev, "frozenSimulations")
	}
	return matched
}

const eng = "engineering/fixtures/"

func research(f files, ev object) {
	r := f.obj(eng + "research.json")
	ed := f.obj("edition.json")["pins"].(object)
	for _, id := range []string{"vendors", "blockedmail"} {
		name := eng + id + "-inputs.json"
		ev["case"] = name
		schedule := f.obj("integrity/acceptance/" + id + ".json")["schedule"].([]any)
		mapping := f.list(name)
		require(len(mapping) == len(schedule) && digest(f[name]) == ed[name], "mapping_commitment")
		var inputs []any
		for i, m := range mapping {
			a, b := m.(object), schedule[i].(object)
			require(a["order"] == float64(i+1) && a["order"] == b["order"] && a["action"] == b["action"], "mapping_order")
			for _, ref := range a["inputs"].([]any) {
				inputs = append(inputs, pointer(r, ref.(string)))
			}
		}
		ev[id] = hash(inputs)
	}
	release := f.obj(eng + "release.json")
	require(r["workflowRelease"] == hash(release) && release["ir"] == hash(f.get(eng+"case-ir.json")) && release["source"] == hash(f.get(eng+"workflow.json")) && release["coreCatalog"] == hash(r["locks"]), "publication_lock")
	for name, lock := range r["locks"].(object) {
		require(release["pins"].(object)[name] == hash(lock), "lock_pin")
	}
	for _, name := range []string{"host", "bundle", "release"} {
		require(hash(f.obj(eng + "signed-" + name + ".json")["payload"]) == hash(f.get(eng+name+".json")), "publication_payload")
	}
	bundle := f.obj(eng + "bundle.json")
	entries := bundle["entries"].([]any)
	require(len(entries) == 5, "bundle_count")
	seen := map[string]bool{}
	for i, file := range []string{"merge-input", "mail", "capability", "target", "binding"} {
		var body object
		if i < 2 {
			body = f.obj("engineering/contracts/" + file + ".schema.json")
			delete(body, "$schema")
		} else {
			body = f.obj(eng + file + ".json")
		}
		entry := entries[i].(object)
		require(entry["body"] == hash(body), "bundle_body")
		for _, dep := range entry["requires"].([]any) {
			require(seen[dep.(string)], "bundle_dependency")
		}
		seen[hash(entry)] = true
	}
	require(pointer(bundle, "/roots/0") == hash(entries[4]), "bundle_root")
	host := f.obj(eng + "host.json")
	found := false
	for _, v := range host["allowed"].([]any) {
		a := v.(object)
		if a["kind"] == "workflow" && a["binding"] == hash(f.get(eng+"binding.json")) && a["entry"] == hash(release) {
			found = true
		}
	}
	require(found, "host_lock")
	for _, pair := range [][3]string{{"admission", "parent", "boundary"}, {"revisedAdmission", "revision", "revisedBoundary"}} {
		a := r[pair[0]].(object)["payload"].(object)
		require(a["plan"] == hash(r[pair[1]]) && a["boundary"] == hash(r[pair[2]]), "admission")
	}
	parent := hash(pointer(r, "/admission/payload"))
	branches := r["branches"].([]any)
	require(len(branches) == 3, "branch_count")
	for i, v := range branches {
		b := v.(object)
		delegation := b["delegation"].(object)
		node := pointer(r, fmt.Sprintf("/parent/nodes/%d/id", i))
		activation := hash([]any{"parent", 1, node})
		child := pointer(b, "/admission/payload").(object)
		link := child["delegated"].(object)
		require(link["delegation"] == hash(delegation) && link["acceptance"] == hash(b["allocation"]) && link["activation"] == activation, "allocation")
		read := hash([]any{child["run"], 1, pointer(b, "/plan/nodes/0/id")})
		require(b["activation"] == read && b["op"] == hash([]any{read, 1, "records"}), "operation_binding")
		require(delegation["ordinal"] == float64(i+1) && delegation["activation"] == activation && delegation["parent"] == parent && delegation["childPlan"] == hash(b["plan"]) && child["plan"] == hash(b["plan"]) && child["activation"] == hash([]any{parent, activation}), "child_admission")
	}
	ev["admissions"] = 5
}
