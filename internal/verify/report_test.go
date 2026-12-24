package verify

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReportDirectoryReplacement(t *testing.T) {
	for _, kind := range []string{"input-link", "new-directory", "retarget-alias"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			input, out, old := filepath.Join(base, "input"), filepath.Join(base, "out"), filepath.Join(base, "old")
			must(t, os.Mkdir(input, 0700))
			must(t, os.Mkdir(out, 0700))
			parent := out
			if kind == "retarget-alias" {
				parent = filepath.Join(base, "alias")
				must(t, os.Symlink(out, parent))
			}
			o := options{root: input, report: filepath.Join(parent, "report.json")}
			dest := o.openReport()
			if dest == nil {
				t.Fatal("initial destination rejected")
			}
			defer dest.dir.Close()

			// Replace the destination between option validation and publication.
			dirs := []string{input, old}
			if kind == "retarget-alias" {
				must(t, os.Rename(parent, old))
				must(t, os.Symlink(input, parent))
			} else {
				must(t, os.Rename(out, old))
				if kind == "input-link" {
					must(t, os.Symlink(input, out))
				} else {
					must(t, os.Mkdir(out, 0700))
					dirs = append(dirs, out)
				}
			}
			data := []byte("{}")
			if dest.writeEvidence(digest(data), data) == nil {
				t.Error("accepted evidence destination")
			}
			if dest.writeReport(data) == nil {
				t.Error("accepted report destination")
			}
			for _, dir := range dirs {
				entries, err := os.ReadDir(dir)
				must(t, err)
				if len(entries) != 0 {
					t.Errorf("unexpected files in %s: %v", dir, entries)
				}
			}
		})
	}
}

func TestReportPublication(t *testing.T) {
	for _, command := range []string{"verify", "check-history-profile"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			missing := filepath.Join(dir, "missing")
			run := func(name string) int {
				args := []string{"--root", missing, "--report", filepath.Join(dir, name)}
				if command == "verify" {
					return Run(append([]string{"schemas"}, args...), io.Discard, io.Discard)
				}
				return CheckHistoryProfile(append(args, "--profile", missing), io.Discard, io.Discard)
			}
			if run("one") != 2 || run("two") != 2 || run("one") != 3 {
				t.Fatal("expected two blocked reports and overwrite refusal")
			}
			raw, err := os.ReadFile(filepath.Join(dir, "one"))
			must(t, err)
			report := parse(raw).(object)
			if report["reason"] != "input_missing" || report["exit"] != float64(2) {
				t.Fatal(string(raw))
			}
			entries, err := os.ReadDir(dir)
			must(t, err)
			for _, entry := range entries {
				info, err := entry.Info()
				must(t, err)
				if info.Mode() != 0600 {
					t.Fatal(entry.Name(), info.Mode())
				}
			}
			if command == "check-history-profile" {
				if len(entries) != 2 || report["outcome"] != "BLOCKED" || report["releaseEligible"] != false {
					t.Fatal(string(raw))
				}
				return
			}
			if len(entries) != 3 || report["status"] != "BLOCKED" {
				t.Fatal(string(raw))
			}
			id := report["evidence"].([]any)[0].(string)[len("sha256:"):]
			path := filepath.Join(dir, id+".json")
			data, err := os.ReadFile(path)
			must(t, err)
			if digest(data) != id {
				t.Fatal("wrong evidence digest")
			}
			must(t, os.Rename(path, path+".original"))
			must(t, os.Symlink(filepath.Base(path)+".original", path))
			if run("three") != 3 {
				t.Fatal("accepted symlink evidence")
			}
			must(t, os.Rename(path, path+".link"))
			must(t, os.WriteFile(path, []byte("invalid"), 0600))
			if run("three") != 3 {
				t.Fatal("accepted corrupt evidence")
			}
			if _, err := os.Stat(filepath.Join(dir, "three")); !os.IsNotExist(err) {
				t.Fatal("published without valid evidence")
			}
		})
	}
}
