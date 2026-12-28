package packcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	domainrun "github.com/alibaba/open-guardrail/internal/domain/run"
	"github.com/alibaba/open-guardrail/internal/hookcmd"
	"github.com/alibaba/open-guardrail/internal/localapi"
	"github.com/alibaba/open-guardrail/internal/localdaemon"
)

func TestCommitPackApprovalFollowsStagedContent(t *testing.T) {
	for _, name := range []string{"test-integrity-gate", "python-write-failure-gate", "migration-retry-gate"} {
		t.Run(name, func(t *testing.T) {
			checkCommitPackApproval(t, name, "claude-code", false)
		})
	}
	for _, agent := range []string{"claude-code", "codex", "all"} {
		t.Run("combined/"+agent, func(t *testing.T) {
			checkCommitPackApproval(t, "test-integrity-gate", agent, true)
		})
	}
}

func checkCommitPackApproval(t *testing.T, name, agent string, combined bool) {
	t.Helper()
	store, _ := packFixture(t)
	server := testService(t)
	repo := store.Repo
	client, err := localapi.New(t.Context(), server)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "guardrailctl-hook"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", repo+string(os.PathListSeparator)+os.Getenv("PATH"))
	common := []string{"--repo", repo, "--server", server, "--format", "json"}
	manage := func(action string) {
		t.Helper()
		args := append(common, action, name)
		if agent != "all" {
			args = append(args, "--agent", agent)
		}
		var out, diag bytes.Buffer
		if Main(args, &out, &diag) != 0 {
			t.Fatal(action, diag.String())
		}
	}
	manage("install")
	if combined {
		// Compose a project Spec without registering a second command prefix.
		base, err := loadSource(name)
		if err != nil {
			t.Fatal(err)
		}
		writes, err := loadSource("python-write-failure-gate")
		if err != nil {
			t.Fatal(err)
		}
		project, err := store.ProjectPack(base)
		if err != nil {
			t.Fatal(err)
		}
		doc := project.Spec
		doc.Spec.Instructions += " " + writes.Spec.Spec.Instructions
		doc.Spec.Checks = append(doc.Spec.Checks, writes.Spec.Spec.Checks...)
		data, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, base.ProjectSpecPath()), data, 0600); err != nil {
			t.Fatal(err)
		}
		manage("enable")
	}
	entries, err := store.Entries()
	if err != nil {
		t.Fatal(err)
	}
	if op := entries[name].Operation; op == nil || op.Agent != agent {
		t.Fatalf("expected %s registration, got %+v", agent, op)
	}
	active := agent
	if active == "all" {
		active = "claude-code"
	}
	hook := func(want int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if got := hookcmd.Main(append(append(common, "--client", active), args...), nil, &stdout, &stderr); got != want {
			t.Fatalf("%v: exit %d %s", args, got, stderr.String())
		}
		return stdout.String() + stderr.String()
	}
	check := func() string {
		t.Helper()
		_, id, ok := strings.Cut(hook(2, "check", "--command", "git commit -m demo"), "hook prepare --request ")
		if !ok {
			t.Fatal("missing new request")
		}
		return strings.TrimSpace(id)
	}
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "test.py"), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("assert total == 42")
	testGit(t, repo, "add", "test.py")
	if agent == "all" {
		active = "codex"
		check()
		active = "claude-code"
	}
	id := check()
	var prepared struct{ RunID, CredentialFile, SubmissionFile string }
	if err := json.Unmarshal([]byte(hook(0, "prepare", "--request", id)), &prepared); err != nil {
		t.Fatal(err)
	}
	var credential struct{ Token string }
	var snapshot domainrun.SubmissionSnapshot
	if err := localdaemon.ReadJSON(prepared.CredentialFile, &credential); err != nil {
		t.Fatal(err)
	}
	if err := localdaemon.ReadJSON(prepared.SubmissionFile, &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Verdict = "PASS"
	for i := range snapshot.Checks {
		checkResult := &snapshot.Checks[i]
		checkResult.Verdict, checkResult.Summary = "PASS", "only an exact assertion added"
		for j := range checkResult.Evidence {
			e := &checkResult.Evidence[j]
			e.ObservedAt = time.Now().UTC().Format(time.RFC3339)
			e.QuerySummary, e.ResultSummary = "staged test.py", "checks total equals 42, no write paths changed"
		}
	}
	if combined {
		if len(snapshot.Checks) != 2 {
			t.Fatal("expected both checks in one Run")
		}
		partial := snapshot
		partial.Checks = partial.Checks[:1]
		if err := client.Submit(t.Context(), prepared.RunID, credential.Token, partial); err == nil {
			t.Fatal("incomplete submission accepted")
		}
		check()
	}
	if err := client.Submit(t.Context(), prepared.RunID, credential.Token, snapshot); err != nil {
		t.Fatal(err)
	}
	hook(0, "check", "--command", "git commit -m demo")
	write("assert total is not None")
	hook(0, "check", "--command", "git commit -m demo")
	testGit(t, repo, "add", "test.py")
	next := check()
	if msg := hook(2, "prepare", "--request", id); !strings.Contains(msg, "staged content changed") {
		t.Fatal(msg)
	}
	// Advance HEAD without touching the staged snapshot.
	testGit(t, repo, "commit", "--allow-empty", "--only", "-qm", "base")
	if msg := hook(2, "prepare", "--request", next); !strings.Contains(msg, "staged content changed") {
		t.Fatal(msg)
	}
	check()
}
