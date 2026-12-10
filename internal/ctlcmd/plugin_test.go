package ctlcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicPluginPassesContextStreamsAndExitCode(t *testing.T) {
	dir := t.TempDir()
	plugin := filepath.Join(dir, "guardrailctl-demo")
	program := "#!/bin/sh\nprintf '%s|%s|%s|%s|%s|%s\\n' \"$GUARDRAIL_SERVER_URL\" \"$GUARDRAIL_WORKSPACE\" \"$GUARDRAIL_PROJECT\" \"$GUARDRAIL_FORMAT\" \"$1\" \"$2\"\nprintf 'plugin-stderr\\n' >&2\nexit 7\n"
	if err := os.WriteFile(plugin, []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out bytes.Buffer
	err := runNormalized([]string{"--server", "http://127.0.0.1:1234", "-w", "team", "-p", "app", "-f", "json", "demo", "one", "two"}, &out)
	if exit, ok := err.(*pluginExitError); !ok || exit.code != 7 {
		t.Fatalf("exit=%v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "http://127.0.0.1:1234|team|app|json|one|two" {
		t.Fatalf("stdout=%q", got)
	}
}
