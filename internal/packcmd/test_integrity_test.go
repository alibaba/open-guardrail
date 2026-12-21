package packcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domainrun "github.com/alibaba/open-guardrail/internal/domain/run"
	"github.com/alibaba/open-guardrail/internal/hookcmd"
	"github.com/alibaba/open-guardrail/internal/localapi"
	"github.com/alibaba/open-guardrail/internal/localdaemon"
)

func TestIntegrityApprovalFollowsStagedContent(t *testing.T) {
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
	common := []string{"--repo", repo, "--server", server, "--format", "json", "--agent", "claude-code"}
	var out, diag bytes.Buffer
	if Main(append(common, "install", "test-integrity-gate"), &out, &diag) != 0 {
		t.Fatal(diag.String())
	}
	hook := func(want int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if got := hookcmd.Main(append(common, args...), nil, &stdout, &stderr); got != want {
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
	checkResult := &snapshot.Checks[0]
	checkResult.Verdict, checkResult.Summary = "PASS", "exact result"
	for i := range checkResult.Evidence {
		e := &checkResult.Evidence[i]
		e.ObservedAt = time.Now().UTC().Format(time.RFC3339)
		e.QuerySummary, e.ResultSummary = "staged test.py", "checks total equals 42"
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
