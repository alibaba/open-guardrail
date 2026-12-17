package hookcmd

import (
	"strings"
	"testing"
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
