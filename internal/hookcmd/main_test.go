package hookcmd

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/alibaba/open-guardrail/internal/localdaemon"
)

func TestReadActionCursorBeforeShellExecution(t *testing.T) {
	o := &options{repo: "/repo", client: "cursor"}
	payload := `{"command": "git push origin main", "cwd": "/work", "sandbox": false, "hook_event_name": "beforeShellExecution"}`
	command, cwd, tool, event, err := readAction(o, strings.NewReader(payload))
	if err != nil || command != "git push origin main" || cwd != "/work" || tool != "Bash" || !event {
		t.Fatalf("cursor payload not mapped: %q %q %q %v %v", command, cwd, tool, event, err)
	}
}

func TestReadActionCursorWithoutCommand(t *testing.T) {
	o := &options{repo: "/repo", client: "cursor"}
	_, _, _, _, err := readAction(o, strings.NewReader(`{"cwd": "/work"}`))
	if err == nil || !strings.Contains(err.Error(), "beforeShellExecution event has no shell command") {
		t.Fatalf("missing command must fail clearly: %v", err)
	}
}

func TestReadActionPreToolUseUnchanged(t *testing.T) {
	o := &options{repo: "/repo"}
	payload := `{"cwd": "/work", "tool_name": "Bash", "tool_input": {"command": "git push"}}`
	command, cwd, tool, event, err := readAction(o, strings.NewReader(payload))
	if err != nil || command != "git push" || cwd != "/work" || tool != "Bash" || !event {
		t.Fatalf("PreToolUse mapping changed: %q %q %q %v %v", command, cwd, tool, event, err)
	}
}

// A Cursor beforeShellExecution event must reach an enabled direct Git
// rule registered for the cursor client and produce the check decision
// (blocked, exit 2), like the PreToolUse clients. The same event under
// another client, and a git command outside the rule prefix, pass.
func TestCursorCheckAppliesDirectGitRule(t *testing.T) {
	root := commandFixture(t, 1)
	home, err := localdaemon.Home()
	if err != nil {
		t.Fatal(err)
	}
	reg, err := readRegistry(registryPath(home, root))
	if err != nil {
		t.Fatal(err)
	}
	reg.Rules[0].Name = "git-push"
	reg.Rules[0].Prefix = []string{"git", "push"}
	reg.Rules[0].Agent = "cursor"
	if err := localdaemon.WriteJSON(registryPath(home, root), reg); err != nil {
		t.Fatal(err)
	}
	check := func(client, command string) (int, string) {
		t.Helper()
		var out, diag bytes.Buffer
		var payload string
		if client == "cursor" {
			payload = fmt.Sprintf(`{"command":%q,"cwd":%q,"sandbox":false,"hook_event_name":"beforeShellExecution"}`, command, root)
		} else {
			payload = fmt.Sprintf(`{"cwd":%q,"tool_name":"exec_command","tool_input":{"cmd":%q}}`, root, command)
		}
		code := Main([]string{"check", "--client", client}, bytes.NewBufferString(payload), &out, &diag)
		return code, diag.String()
	}
	if code, diag := check("cursor", "git push origin main"); code != 2 {
		t.Fatalf("cursor git push must be blocked by the direct rule: exit %d (%s)", code, diag)
	}
	if code, diag := check("codex", "git push origin main"); code != 0 {
		t.Fatalf("cursor-scoped rule must not apply to codex: exit %d (%s)", code, diag)
	}
	if code, diag := check("cursor", "git status"); code != 0 {
		t.Fatalf("git status is outside the git push rule: exit %d (%s)", code, diag)
	}
}
