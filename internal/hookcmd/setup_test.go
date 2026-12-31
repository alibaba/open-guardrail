package hookcmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alibaba/open-guardrail/internal/localdaemon"
)

func TestSetupIsIdempotentAndUninstallPreservesInterveningEdits(t *testing.T) {
	home, repo, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "guardrailctl-hook"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(repo, ".claude", "settings.json")
	original := map[string]any{"permissions": map[string]any{"allow": []any{"Read"}},
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{"matcher": "Bash", "hooks": []any{
			map[string]any{"type": "command", "command": "user-owned-hook"}}}}}}
	if err := localdaemon.WriteJSON(config, original); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := Setup(repo, "project", "claude-code", false); err != nil {
			t.Fatal(err)
		}
	}
	value, _, err := readConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	_, groups, err := hookGroups(value)
	if err != nil || len(groups) != 2 {
		t.Fatalf("setup duplicated or removed hooks: %v %v", groups, err)
	}
	value["userEditAfterInstallation"] = "keep this newer edit"
	if err := localdaemon.WriteJSON(config, value); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(repo, "project", "claude-code", false); err != nil {
		t.Fatal(err)
	}
	value, _, err = readConfig(config)
	if err != nil || value["userEditAfterInstallation"] != "keep this newer edit" {
		t.Fatalf("uninstall restored stale configuration: %v %v", value, err)
	}
	_, groups, err = hookGroups(value)
	if err != nil || len(groups) != 1 {
		t.Fatalf("uninstall removed unrelated hook: %v %v", groups, err)
	}
	raw, _ := json.Marshal(groups)
	if string(raw) != `[{"hooks":[{"command":"user-owned-hook","type":"command"}],"matcher":"Bash"}]` {
		t.Fatalf("unrelated hook changed: %s", raw)
	}
}

// The install path needs an executable named guardrailctl-hook on PATH,
// which Windows cannot fake in a temp dir (no exec bit, PATHEXT lookup), so
// the write path is covered by Linux CI. Here: the dry-run plan targets the
// Cursor config, and a real uninstall removes only our entry.
func TestCursorSetupPlanAndUninstallPreservesOtherEntries(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	records, err := Setup(repo, "project", "cursor", true)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(repo, ".cursor", "hooks.json")
	if len(records) != 1 || records[0].Config != config || records[0].Client != "cursor" {
		t.Fatalf("cursor setup plan wrong: %v", records)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote cursor configuration")
	}
	// Real writes go through localdaemon.WithLock, which is macOS/Linux
	// only, so exercise the Cursor entry helpers directly here.
	entries := []any{
		map[string]any{"command": "user-owned-hook"},
		map[string]any{"command": "guardrail-entry", "failClosed": true},
	}
	hooks := map[string]any{"beforeShellExecution": entries,
		"afterFileEdit": []any{map[string]any{"command": "format.sh"}}}
	read, err := cursorEntries(hooks)
	if err != nil || len(read) != 2 {
		t.Fatalf("cursor entries not read: %v %v", read, err)
	}
	kept, err := removeCursorCommand(read, "guardrail-entry")
	if err != nil || len(kept) != 1 || kept[0].(map[string]any)["command"] != "user-owned-hook" {
		t.Fatalf("cursor entry removal wrong: %v %v", kept, err)
	}
	if _, err := cursorEntries(map[string]any{"beforeShellExecution": "not-a-list"}); err == nil {
		t.Fatal("malformed beforeShellExecution must be rejected")
	}
}

func TestCursorSetupIsIdempotentVerifiesCurrentSetupAndUninstallPreservesEdits(t *testing.T) {
	home, repo, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "guardrailctl-hook"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(repo, ".cursor", "hooks.json")
	if _, err := Setup(repo, "project", "cursor", false); err != nil {
		t.Fatal(err)
	}
	value, _, err := readConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if value["version"] != float64(1) {
		t.Fatalf("fresh Cursor hooks.json must declare version 1: %v", value["version"])
	}
	stateHome, err := localdaemon.Home()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := currentSetup(stateHome, config, "cursor"); err != nil {
		t.Fatalf("currentSetup must verify installed Cursor hook: %v", err)
	}
	hooks, _, err := hookGroups(value)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := cursorEntries(hooks)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 Cursor entry after initial setup: %v %v", entries, err)
	}
	cursorObj, ok := entries[0].(map[string]any)
	if !ok || cursorObj["failClosed"] != true {
		t.Fatalf("expected failClosed Cursor entry: %v", entries[0])
	}
	if _, hasMatcher := cursorObj["matcher"]; hasMatcher {
		t.Fatalf("Cursor entry must not hardcode a static git matcher: %v", cursorObj)
	}
	hooks["beforeShellExecution"] = append([]any{map[string]any{"command": "user-owned-hook"}}, entries...)
	hooks["afterFileEdit"] = []any{map[string]any{"command": "format.sh"}}
	value["hooks"] = hooks
	value["userEditAfterInstallation"] = "keep this newer edit"
	if err := localdaemon.WriteJSON(config, value); err != nil {
		t.Fatal(err)
	}
	if _, err := Setup(repo, "project", "cursor", false); err != nil {
		t.Fatal(err)
	}
	value, _, err = readConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	hooks, _, err = hookGroups(value)
	if err != nil {
		t.Fatal(err)
	}
	entries, err = cursorEntries(hooks)
	if err != nil || len(entries) != 2 {
		t.Fatalf("idempotent Cursor setup duplicated or dropped hooks: %v %v", entries, err)
	}
	if _, err := currentSetup(stateHome, config, "cursor"); err != nil {
		t.Fatalf("currentSetup failed after idempotent Cursor setup: %v", err)
	}
	if err := Uninstall(repo, "project", "cursor", false); err != nil {
		t.Fatal(err)
	}
	value, _, err = readConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if value["version"] != float64(1) || value["userEditAfterInstallation"] != "keep this newer edit" {
		t.Fatalf("uninstall lost version or intervening edits: %v", value)
	}
	hooks, _, err = hookGroups(value)
	if err != nil {
		t.Fatal(err)
	}
	entries, err = cursorEntries(hooks)
	if err != nil || len(entries) != 1 || entries[0].(map[string]any)["command"] != "user-owned-hook" {
		t.Fatalf("uninstall did not preserve user Cursor hook: %v %v", entries, err)
	}
	if _, ok := hooks["afterFileEdit"]; !ok {
		t.Fatalf("uninstall removed unrelated Cursor event: %v", hooks)
	}
}

func TestDryRunAndProbeExecutionCannotClaimHostVerified(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	if _, err := Setup(repo, "project", "codex", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".codex", "hooks.json")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote client configuration")
	}
	stateHome, _ := localdaemon.Home()
	record := SetupRecord{Client: "codex", Config: "project-hooks", ConfigDigest: "definition-one"}
	nonce, err := localdaemon.ID()
	if err != nil {
		t.Fatal(err)
	}
	probe := hostProbe{Nonce: nonce, Client: record.Client, Config: record.Config, ConfigDigest: record.ConfigDigest,
		CreatedAt: time.Now().Unix(), BlockedAt: time.Now().Unix()}
	if err := localdaemon.WriteJSON(probePath(stateHome, nonce), probe); err != nil {
		t.Fatal(err)
	}
	if state, _ := verifiedProbe(stateHome, record); state != "host_verified" {
		t.Fatalf("matching blocked probe did not verify: %s", state)
	}
	if err := recordProbeExecution(nonce); err != nil {
		t.Fatal(err)
	}
	if state, _ := verifiedProbe(stateHome, record); state != "host_verification_failed" {
		t.Fatalf("executed probe was reported as enforced: %s", state)
	}
	record.ConfigDigest = "definition-two"
	if state, _ := verifiedProbe(stateHome, record); state != "pending_host_verification" {
		t.Fatalf("old probe verified a changed definition: %s", state)
	}
}

func TestUninstallMissingConfigRemovesOnlySetupRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	home, err := localdaemon.Home()
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []string{"claude-code", "codex", "cline", "cursor"} {
		config, err := configPath(repo, "project", client)
		if err != nil {
			t.Fatal(err)
		}
		record := setupRecordPath(home, config)
		if err := localdaemon.WriteJSON(record, SetupRecord{Client: client, Config: config}); err != nil {
			t.Fatal(err)
		}
		if err := Uninstall(repo, "project", client, true); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(record); err != nil {
			t.Fatalf("dry-run removed record: %v", err)
		}
		for i := 0; i < 2; i++ {
			if err := Uninstall(repo, "project", client, false); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range []string{record, config} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("uninstall retained record or recreated config: %s: %v", path, err)
			}
		}
	}
}

func TestRegisteredCheckerFallback(t *testing.T) {
	root := filepath.Join(t.TempDir(), "a user's $project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("PATH", root)
	primary := filepath.Join(root, "guardrailctl-hook")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(primary, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(`[ "$1" = check ] && [ "$2" = --client ] && [ "$4" = --managed-config ] || exit 1
IFS= read -r event || exit 1
case "$event" in
  allow) exit 0 ;;
  *) echo denied >&2; exit 2 ;;
esac`)
	home, _ := localdaemon.Home()
	fallback, err := checkerFallback(home, primary, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Setup(root, "project", "all", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fallback); !os.IsNotExist(err) {
		t.Fatal("dry run installed checker")
	}
	records, err := Setup(root, "project", "all", false)
	if err != nil || len(records) != 2 {
		t.Fatalf("setup: %v %v", records, err)
	}
	if st, err := os.Stat(fallback); err != nil || st.Mode().Perm() != 0700 {
		t.Fatalf("private copy: %v %v", st, err)
	}
	check := func(event string, code int, want string) {
		t.Helper()
		for _, record := range records {
			cmd := exec.Command("/bin/sh", "-c", record.Command)
			cmd.Stdin = strings.NewReader(event + "\n")
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || string(out) != want {
				t.Fatalf("%s %s: %v output=%q", record.Client, event, err, out)
			}
		}
	}
	check("allow", 0, "")
	check("block", 2, "denied\n")
	// A failing primary must never be retried as an allow on the fallback.
	write("exit 1")
	check("allow", 2, "")
	if err := os.Chmod(primary, 0600); err != nil {
		t.Fatal(err)
	}
	check("allow", 0, "")
	check("block", 2, "denied\n")
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}
	check("allow", 0, "")
	check("block", 2, "denied\n")
	if err := os.Remove(fallback); err != nil {
		t.Fatal(err)
	}
	check("allow", 2, "OpenGuardrail checker unavailable; reinstall and rerun hook setup\n")
	write("exit 0")
	check("allow", 0, "")
}
