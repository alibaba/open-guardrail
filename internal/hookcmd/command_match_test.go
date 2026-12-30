package hookcmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alibaba/open-guardrail/internal/localdaemon"
)

func commandFixture(t testing.TB, n int) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root, err := projectDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, _ := localdaemon.Home()
	reg := commandRegistry{Version: 1, Rules: []commandRule{}}
	for i := 0; i < n; i++ {
		reg.Rules = append(reg.Rules, commandRule{Name: fmt.Sprintf("rule-%d", i), Prefix: []string{"artifact", fmt.Sprintf("action%d", i)}, Enabled: true, Agent: "all"})
	}
	if n > 0 {
		reg.Rules[0].Prefix[1] = "promote"
		if err := localdaemon.WriteJSON(registryPath(home, root), reg); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestUnmatchedCommandIsolation(t *testing.T) {
	root := commandFixture(t, 1)
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(503) }))
	defer server.Close()
	marker := filepath.Join(root, "git-invoked")
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "git"), []byte("#!/bin/sh\n: > "+quote(marker)+"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	check := func(command string, code int) {
		t.Helper()
		var out, diag bytes.Buffer
		got := Main([]string{"check", "--server", server.URL, "--cwd", child, "--command", command}, nil, &out, &diag)
		if got != code || out.Len() != 0 || (code == 0 && diag.Len() != 0) || (code == 2 && !bytes.Contains(diag.Bytes(), []byte("rule-0"))) {
			t.Fatalf("%q code %d output %s %s", command, got, out.String(), diag.String())
		}
	}
	if err := localdaemon.WriteFile(filepath.Join(root, ".guardrail", "packs.lock.json"), []byte(`{"schemaVersion":"guardrail.packs-lock/v1","packs":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"git status", "git push origin main:target", "npm install", "artifact list", "artifact promote-preview", "echo 'artifact promote'", "echo artifact promote", "pwd && ls", "false", "ls $dir", "printf '%s' 'artifact promote'", "bash -c 'echo artifact promote'", "sh -c -- 'echo artifact promote'", "bash --rcfile /dev/null -c 'echo artifact promote'"} {
		check(cmd, 0)
	}
	for _, cmd := range []string{
		"artifact promote", "artifact promote --env staging", "/bin/artifact 'promote'", "cd child && artifact promote",
		"echo $(artifact promote)", "env X=y artifact promote", "bash -c 'artifact promote'", "artifact $action",
		"timeout 5 artifact promote", "sudo -u demo artifact promote", "nice -n 5 artifact promote", "command artifact promote",
		"sh -c -- 'artifact promote'", "bash -c -- 'artifact promote'", "sh -c - 'artifact promote'",
		"bash --rcfile /dev/null -c 'artifact promote'", "bash --init-file /dev/null -c 'artifact promote'",
		"sh -o errexit -c 'artifact promote'", "sh +o errexit -c 'artifact promote'",
		"bash -O extglob -c 'artifact promote'", "bash -c -e 'artifact promote'",
		"dash -c 'artifact promote'", "ksh -c 'artifact promote'", "tcsh -c 'artifact promote'",
		"xargs artifact promote", "caffeinate artifact promote", "stdbuf -oL artifact promote",
	} {
		check(cmd, 2)
	}
	for _, wrapper := range []string{
		"sudo -p 'x'", "sudo --prompt prompt -u demo", "sudo -np prompt",
		"timeout -s KILL 30", "timeout --kill-after 2s --signal TERM 5s",
		"timeout -sKILL -- 30", "sudo --prompt=x --", "nice --adjustment=5",
		"nice --adjustment 5", "sudo -p x timeout -s KILL 30 nice --adjustment 5",
		"env -S 'X=y'", "env --split-string='-i X=y'", "env -SX=y",
	} {
		check(wrapper+" artifact promote", 2)
		check(wrapper+" artifact promote-preview", 0)
		check(wrapper+" echo artifact promote", 0)
	}
	check("env -S 'X=y artifact' promote", 2)
	check("env -S 'echo' artifact promote", 0)
	check("env -S 'artifact promote' --env staging", 2)
	check("env --split-string 'X=y timeout -s KILL' 10 artifact promote", 2)
	check("env -S 'X=y' echo $(artifact promote)", 2)
	check("sudo -p 'artifact promote' echo ok", 0)
	if calls.Load() != 0 {
		t.Fatalf("unexpected HTTP calls: %d", calls.Load())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("Git was started")
	}
	home, _ := localdaemon.Home()
	files, err := os.ReadDir(filepath.Join(home, "local"))
	if err != nil || len(files) != 1 || files[0].Name() != "commands" {
		t.Fatalf("unexpected local state: %v %v", files, err)
	}
}

func TestCommitWithGlobalOptions(t *testing.T) {
	root := commandFixture(t, 0)
	home, err := localdaemon.Home()
	if err != nil {
		t.Fatal(err)
	}
	reg := commandRegistry{Version: 1, Rules: []commandRule{{Name: "review", Prefix: []string{"git", "commit"}, Agent: "all", Enabled: true}}}
	if err := localdaemon.WriteJSON(registryPath(home, root), reg); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{
		"git -C . commit -m demo", "git -c color.ui=false commit", "git -C sub -c x.y=z commit",
		"env git --no-pager commit", "git -C . $action",
		"git --git-dir .git --work-tree . commit -m demo",
		"git --git-dir=.git --work-tree=. commit", "git --namespace team commit",
		"git --config-env color.ui=COLOR commit", "git --attr-source HEAD commit",
		"git --shallow-file shallow commit", "git --exec-path=/tools commit",
		"git --unknown-option value commit", "git --git-dir",
	} {
		if _, err := checkCommandRules(t.Context(), &options{}, cmd, root); err == nil || !strings.Contains(err.Error(), "direct command") {
			t.Errorf("%q: expected direct command guidance, got %v", cmd, err)
		}
	}
	for _, cmd := range []string{
		"git -C . status", "git -C commit log", "git -c color.ui=false diff",
		"git --no-pager log --grep commit", "git -C . push origin main", "echo git -C . commit",
		"git --namespace commit status", "git --git-dir commit status", "git --work-tree commit log",
		"git --exec-path commit", "git --html-path commit", "git --man-path commit",
		"git --info-path commit", "git -v commit", "git --list-cmds=builtins commit",
		"git --config-env=color.ui=COLOR status", "git --no-optional-locks status",
	} {
		if _, err := checkCommandRules(t.Context(), &options{}, cmd, root); err != nil {
			t.Errorf("%q: %v", cmd, err)
		}
	}
	// Non-commit Git rules must also inspect global Git options.
	reg.Rules = append(reg.Rules, commandRule{Name: "tag-gate", Prefix: []string{"git", "tag"}, Agent: "all", Enabled: true})
	if err := localdaemon.WriteJSON(registryPath(home, root), reg); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"git -C . tag v1.0.0", "git -c user.name=x tag v1.0.0"} {
		if _, err := checkCommandRules(t.Context(), &options{}, cmd, root); err == nil || !strings.Contains(err.Error(), "direct command") {
			t.Errorf("%q: expected non-commit git global option to be blocked, got %v", cmd, err)
		}
	}
	// Direct git commit rules must reject index-bypassing options like -a / pathspecs.
	for _, cmd := range []string{"git commit -a -m demo", "git commit -am demo", "git commit --all -m demo", "git commit foo.go -m demo"} {
		if _, err := checkCommandRules(t.Context(), &options{}, cmd, root); err == nil || !strings.Contains(err.Error(), "stage changes with git add") {
			t.Errorf("%q: expected index-bypass commit to be rejected, got %v", cmd, err)
		}
	}
}

func TestCommandRuleScope(t *testing.T) {
	root := commandFixture(t, 1)
	other := t.TempDir()
	if err := checkAction(t.Context(), &options{}, "artifact promote", other, "Bash"); err != nil {
		t.Fatal(err)
	}
	home, _ := localdaemon.Home()
	path := registryPath(home, root)
	reg, err := readRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	reg.Rules[0].Agent = "codex"
	if err := localdaemon.WriteJSON(path, reg); err != nil {
		t.Fatal(err)
	}
	for _, client := range []string{"codex", "claude-code"} {
		var out, diag bytes.Buffer
		input := bytes.NewBufferString(fmt.Sprintf(`{"cwd":%q,"tool_name":"exec_command","tool_input":{"cmd":"artifact promote"}}`, root))
		code := Main([]string{"check", "--client", client}, input, &out, &diag)
		if (code == 2) != (client == "codex") {
			t.Fatalf("%s: %s", client, diag.String())
		}
	}
}

// Include process startup, Cobra, JSON input and disk reads. Build once outside
// the timed region. This measures the plugin, excluding host scheduling.
func BenchmarkUnmatchedHookProcess(b *testing.B) {
	binary := filepath.Join(b.TempDir(), "guardrailctl-hook")
	if data, err := exec.Command("go", "build", "-o", binary, "../../cmd/guardrailctl-hook").CombinedOutput(); err != nil {
		b.Fatalf("%v: %s", err, data)
	}
	for _, count := range []int{0, 1, 100} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			root := commandFixture(b, count)
			input := []byte(fmt.Sprintf(`{"cwd":%q,"tool_name":"Bash","tool_input":{"command":"artifact list"}}`, root))
			samples := make([]time.Duration, b.N)
			b.ResetTimer()
			for i := range samples {
				start := time.Now()
				cmd := exec.Command(binary, "check", "--client", "claude-code")
				cmd.Stdin = bytes.NewReader(input)
				data, err := cmd.CombinedOutput()
				samples[i] = time.Since(start)
				if err != nil || len(data) != 0 {
					b.Fatalf("%v: %s", err, data)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(samples[0].Microseconds()), "first-us")
			slices.Sort(samples)
			b.ReportMetric(float64(samples[(b.N-1)/2].Microseconds()), "p50-us")
			b.ReportMetric(float64(samples[(b.N*95-1)/100].Microseconds()), "p95-us")
		})
	}
}

func TestPrepareRejectsInvalidRequestBeforeConnecting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, expired := range []bool{true, false} {
		p := pendingCommand{Created: time.Now().Unix()}
		if expired {
			p.Created -= 601
		}
		id := p.id()
		if !expired {
			p.Action.Client = "changed"
		}
		dir, err := requestDir(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := localdaemon.WriteJSON(filepath.Join(dir, "request.json"), p); err != nil {
			t.Fatal(err)
		}
		var out, diag bytes.Buffer
		if Main([]string{"prepare", "--request", id}, nil, &out, &diag) != 2 || !bytes.Contains(diag.Bytes(), []byte("expired or modified")) {
			t.Fatal(diag.String())
		}
	}
}

func TestPruneCommandRequests(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now()
	for _, tc := range []struct {
		name   string
		age    time.Duration
		ttl    time.Duration
		edited bool
	}{
		{"pending", time.Minute, 0, false}, {"expired", 11 * time.Minute, 0, false}, {"active-run", 12 * time.Minute, time.Minute, false}, {"expired-run", 13 * time.Minute, -time.Minute, false}, {"edited", 14 * time.Minute, -time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := pendingCommand{Created: now.Add(-tc.age).Unix(), Nonce: tc.name}
			dir, err := requestDir(p.id())
			if err != nil {
				t.Fatal(err)
			}
			write := func(name, data string) {
				t.Helper()
				if err := localdaemon.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := localdaemon.WriteJSON(filepath.Join(dir, "request.json"), p); err != nil {
				t.Fatal(err)
			}
			if tc.ttl != 0 {
				write("credential.json", fmt.Sprintf(`{"expiresAt":%d}`, now.Add(tc.ttl).Unix()))
				write("attempt", localdaemon.Digest([]byte("empty")))
				write("submission.json", "empty")
				if tc.edited {
					write("submission.json", "my evidence")
				}
			}
			pruneRequests(filepath.Dir(dir), now)
			present := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
			keep := tc.age < requestLifetime || tc.ttl > 0
			if present("request.json") != keep || present("credential.json") != (tc.ttl > 0) || present("submission.json") != (tc.edited || tc.ttl > 0) || present(".") != (keep || tc.edited) {
				t.Fatal("incorrect request retention")
			}
		})
	}
}

func TestSuffixWrapperBoundedRecursion(t *testing.T) {
	rules := []commandRule{{Name: "rule-0", Prefix: []string{"artifact", "promote"}, Enabled: true, Agent: "all"}}
	manyXargs := strings.Repeat("xargs ", 40)
	if got := nestedMatch(manyXargs+"echo ok", rules, 0); got != "" {
		t.Fatalf("expected benign repeated xargs to pass quickly, got %q", got)
	}
	if got := nestedMatch(manyXargs+"artifact promote", rules, 0); got != "rule-0" {
		t.Fatalf("expected protected command behind repeated xargs to match rule-0, got %q", got)
	}
	deepAlternating := strings.Repeat("xargs env ", 20) + "echo ok"
	if got := nestedMatch(deepAlternating, rules, 0); got != uncertainCommand {
		t.Fatalf("expected deep wrapper nesting to fail closed with uncertainCommand, got %q", got)
	}
}

func TestVerifyOCRSelectionCleanIndexFlags(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=demo", "GIT_AUTHOR_EMAIL=demo@example.com",
			"GIT_COMMITTER_NAME=demo", "GIT_COMMITTER_EMAIL=demo@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	ocrDir := filepath.Join(repo, ".opencodereview")
	if err := os.MkdirAll(ocrDir, 0700); err != nil {
		t.Fatal(err)
	}
	ruleFile := filepath.Join(ocrDir, "rule.json")
	if err := os.WriteFile(ruleFile, []byte(`{"exclude":["generated/**"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".opencodereview/rule.json")
	runGit("commit", "-m", "add ocr rule")
	if err := verifyOCRSelectionClean(repo); err != nil {
		t.Fatalf("clean committed rule.json rejected: %v", err)
	}

	// Modifying rule.json and hiding it via --skip-worktree must still be rejected.
	if err := os.WriteFile(ruleFile, []byte(`{"exclude":["**/*"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	runGit("update-index", "--skip-worktree", ".opencodereview/rule.json")
	if err := verifyOCRSelectionClean(repo); err == nil || !strings.Contains(err.Error(), "differs from HEAD") {
		t.Fatalf("skip-worktree modified rule.json was not rejected: %v", err)
	}
	runGit("update-index", "--no-skip-worktree", ".opencodereview/rule.json")

	// Hiding the same modification via --assume-unchanged must also be rejected.
	runGit("update-index", "--assume-unchanged", ".opencodereview/rule.json")
	if err := verifyOCRSelectionClean(repo); err == nil || !strings.Contains(err.Error(), "differs from HEAD") {
		t.Fatalf("assume-unchanged modified rule.json was not rejected: %v", err)
	}
}
