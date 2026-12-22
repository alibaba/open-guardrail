package ctlcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSharedRunWaitRetriesAndEmitsExpired(t *testing.T) {
	var out bytes.Buffer
	requests := 0
	root := NewRootCmd(RootOptions{
		Name: "guardrailctl",
		Request: func(_ context.Context, _, _ string, _ any, _ bool, _ string) (json.RawMessage, error) {
			requests++
			if requests == 1 {
				return nil, errors.New("temporary connection failure")
			}
			return json.RawMessage(`{"id":"run_1","status":"EXPIRED","deadlineAt":4102444800}`), nil
		},
		Emit:           func(raw json.RawMessage) error { _, err := out.Write(raw); return err },
		InternalError:  errors.New,
		Usage:          errors.New,
		IsRetryable:    func(error) bool { return true },
		WaitRetryAfter: func() time.Duration { return time.Millisecond },
	})
	root.SetArgs([]string{"run", "wait", "run_1", "--interval", "1ms"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "expired") || requests != 2 || !strings.Contains(out.String(), `"status":"EXPIRED"`) {
		t.Fatalf("requests=%d output=%s error=%v", requests, out.String(), err)
	}
}

func TestSharedRunWaitUsesRunDeadline(t *testing.T) {
	root := NewRootCmd(RootOptions{
		Name: "guardrailctl",
		Request: func(_ context.Context, _, _ string, _ any, _ bool, _ string) (json.RawMessage, error) {
			return json.RawMessage(`{"id":"run_1","status":"OPEN","deadlineAt":1}`), nil
		},
		InternalError: errors.New,
		Usage:         errors.New,
	})
	root.SetArgs([]string{"run", "wait", "run_1", "--interval", "1ms"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected bounded wait, got %v", err)
	}
}

func TestSharedSubmissionRejectsCredentialSymlink(t *testing.T) {
	dir := t.TempDir()
	credential := filepath.Join(dir, "credential.json")
	link := filepath.Join(dir, "link.json")
	submission := filepath.Join(dir, "submission.json")
	if err := os.WriteFile(credential, []byte(`{"server":"https://example.com","runId":"run_1","token":"ogrt_test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(credential, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(submission, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	requested := false
	root := NewRootCmd(RootOptions{
		Name: "guardrailctl",
		Request: func(_ context.Context, _, _ string, _ any, _ bool, _ string) (json.RawMessage, error) {
			requested = true
			return nil, nil
		},
		ReadFile:       func(path string, _ int64) ([]byte, error) { return os.ReadFile(path) },
		Usage:          errors.New,
		Server:         func() string { return "https://example.com" },
		SetOperationID: func(string) {},
	})
	root.SetArgs([]string{"run", "submission", "create", "run_1", "--file", submission, "--credential-file", link})
	if err := root.Execute(); err == nil || requested {
		t.Fatalf("expected local rejection without request, err=%v requested=%v", err, requested)
	}
}

func TestAdminWriteIncludesExpectedList(t *testing.T) {
	for _, args := range [][]string{
		{"scene", "set-admins", "deploy", "bob"},
		{"scene", "set-resource-admins", "workspace", "bob"},
		{"policy", "set-admins", "pol_example", "bob"},
	} {
		var sent string
		root := NewRootCmd(RootOptions{
			Name: "guardrailctl",
			Request: func(_ context.Context, _, _ string, body any, _ bool, _ string) (json.RawMessage, error) {
				data, err := json.Marshal(body)
				sent = string(data)
				return json.RawMessage("{}"), err
			},
			Emit:  func(json.RawMessage) error { return nil },
			Usage: errors.New,
		})
		root.SetArgs(append(args, "--expected-maintainers=alice,bob"))
		if err := root.Execute(); err != nil || sent != `{"expectedMaintainers":["alice","bob"],"maintainers":["bob"]}` {
			t.Fatalf("%v: %s %v", args, sent, err)
		}
	}
}
