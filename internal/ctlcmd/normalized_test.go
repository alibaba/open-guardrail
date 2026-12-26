package ctlcmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizedCommandsUseAtomicEndpoints(t *testing.T) {
	yaml := "apiVersion: guardrail.open/v1alpha1\nkind: GuardrailSpec\n# "
	yaml += strings.Repeat("x", (1<<20)-len(yaml))
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		var input struct {
			YAML         string
			SetAsDefault *bool `json:"setAsDefault"`
		}
		switch r.URL.Path {
		case "/api/v1alpha1/scenes/test:initialize", "/api/v1alpha1/policies/policy-1/draft", "/api/v1alpha1/policies/policy-1/draft:publish":
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.YAML != yaml {
				t.Errorf("%s: expected complete 1 MiB YAML, got %d bytes, err=%v", r.URL.Path, len(input.YAML), err)
			}
		}
		switch r.URL.Path {
		case "/api/v1alpha1/meta/capabilities":
			w.Write([]byte(`{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.0.1","maximumVersionExclusive":"99.0.0"}}`))
		case "/api/v1alpha1/scenes/test:initialize":
			if input.SetAsDefault == nil || *input.SetAsDefault {
				t.Error("expected explicit setAsDefault=false")
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"scene":{"key":"test"},"revision":{"id":"rev-1"}}`))
		case "/api/v1alpha1/scenes/test/default-policy":
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "PUT" ||
				string(body["policyId"]) != "null" || string(body["expectedDefaultPolicyId"]) != `"policy-1"` {
				t.Error("expected explicit clear with the current Policy ID")
			}
			w.Write([]byte(`{"key":"test"}`))
		case "/api/v1alpha1/policies/policy-1/draft":
			w.Write([]byte(`{"id":"draft-1"}`))
		case "/api/v1alpha1/policies/policy-1/draft:publish":
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":"rev-2"}`))
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"code":"NOT_FOUND"}`))
		}
	}))
	defer server.Close()
	spec := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(spec, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--server", server.URL, "-f", "json", "scene", "create", "--key", "test", "--name", "Test", "--spec", spec, "--set-as-default=false"},
		{"--server", server.URL, "-f", "json", "scene", "clear-default-policy", "test", "--expected-default", "policy-1"},
		{"--server", server.URL, "-f", "json", "policy", "draft", "save", "policy-1", "--spec", spec},
		{"--server", server.URL, "-f", "json", "policy", "draft", "publish", "policy-1", "--spec", spec},
	} {
		var out bytes.Buffer
		if err := runNormalized(args, &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !json.Valid(out.Bytes()) {
			t.Fatalf("invalid JSON: %s", out.String())
		}
	}
	for _, want := range []string{"POST /api/v1alpha1/scenes/test:initialize", "PUT /api/v1alpha1/scenes/test/default-policy", "PUT /api/v1alpha1/policies/policy-1/draft", "POST /api/v1alpha1/policies/policy-1/draft:publish"} {
		if !strings.Contains(strings.Join(calls, "\n"), want) {
			t.Fatalf("missing %s in calls=%v", want, calls)
		}
	}
}

func TestWorkspaceListUsesSelectedServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1alpha1/workspaces" {
			t.Errorf("path=%s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer server.Close()
	var out bytes.Buffer
	if err := runNormalized([]string{"--server", server.URL, "-f", "json", "workspace", "list"}, &out); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("output=%s", out.String())
	}
}

func TestPublicGlobalFlagFormsAndCoreHelp(t *testing.T) {
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			w.Write([]byte(`{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.0.1","maximumVersionExclusive":"99.0.0"}}`))
			return
		}
		path = r.URL.Path
		w.Write([]byte(`[]`))
	}))
	defer server.Close()
	t.Setenv("GUARDRAIL_WORKSPACE", "team")
	var out bytes.Buffer
	if err := runNormalized([]string{"--server=" + server.URL, "-f=json", "--verbose=false", "scene", "list"}, &out); err != nil {
		t.Fatal(err)
	}
	if path != "/api/v1alpha1/workspaces/team/scenes" || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("path=%s output=%s", path, out.String())
	}
	out.Reset()
	if err := runNormalized([]string{"run", "create", "--help"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--credential-file") || !strings.Contains(out.String(), "--change-set") {
		t.Fatalf("core help lacks flags: %s", out.String())
	}
}

func TestPublicCoreRejectsServerBasePath(t *testing.T) {
	err := runNormalized([]string{"--server=https://example.com/base", "scene", "list"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "origin without a path") {
		t.Fatalf("expected invalid server origin, got %v", err)
	}
}

func TestSharedBindingPreservesDotResourceIDs(t *testing.T) {
	for _, resourceID := range []string{".", ".."} {
		t.Run(resourceID, func(t *testing.T) {
			var escaped string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
					w.Write([]byte(`{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.0.1","maximumVersionExclusive":"99.0.0"}}`))
					return
				}
				escaped = r.URL.EscapedPath()
				w.Write([]byte(`{"policyId":"policy-1"}`))
			}))
			defer server.Close()
			var out bytes.Buffer
			err := runNormalized([]string{"--server", server.URL, "binding", "set", "--scene", "recovery", "--kind", "repository", "--resource-id", resourceID, "--policy-id", "policy-1"}, &out)
			if err != nil {
				t.Fatal(err)
			}
			want := "/api/v1alpha1/scenes/recovery/bindings/repository/" + strings.Repeat("%2E", len(resourceID))
			if escaped != want {
				t.Fatalf("request path = %q, want %q", escaped, want)
			}
		})
	}
}

func TestSharedRunCreateReportsReplayWithoutCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			w.Write([]byte(`{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.0.1","maximumVersionExclusive":"99.0.0"}}`))
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/runtime/v1alpha1/runs" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Write([]byte(`{"id":"run-existing","status":"OPEN"}`))
	}))
	defer server.Close()
	change := filepath.Join(t.TempDir(), "change.json")
	if err := os.WriteFile(change, []byte(`{"changeSetRef":"test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	credential := filepath.Join(t.TempDir(), "credential.json")
	err := runNormalized([]string{"--server", server.URL, "run", "create", "--scene", "test", "--change-set", change, "--operation-id", "replayed", "--credential-file", credential}, &bytes.Buffer{})
	if commandExitCode(err) != exitServerRejected {
		t.Fatalf("exit code = %d, err = %v", commandExitCode(err), err)
	}
	if _, err := os.Stat(credential); !os.IsNotExist(err) {
		t.Fatalf("replayed Run left credential file: %v", err)
	}
}

func TestPublishDraftWithoutSpecUsesCurrentDraftYAML(t *testing.T) {
	const yaml = "apiVersion: guardrail/v1alpha1\nkind: GuardrailSpec\n"
	var posted string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1alpha1/meta/capabilities":
			w.Write([]byte(`{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.0.1","maximumVersionExclusive":"99.0.0"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1alpha1/policies/policy-1/draft":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "draft-1", "policyId": "policy-1", "status": "DRAFT", "yaml": yaml})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1alpha1/policies/policy-1/draft:publish":
			var body struct {
				Yaml string `json:"yaml"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posted = body.Yaml
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":"revision-1"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	var out bytes.Buffer
	if err := runNormalized([]string{"--server", server.URL, "policy", "draft", "publish", "policy-1"}, &out); err != nil {
		t.Fatal(err)
	}
	if posted != yaml {
		t.Fatalf("posted YAML=%q", posted)
	}
}

func TestActivateRevisionReadsCurrentRevisionWhenFlagOmitted(t *testing.T) {
	var expected string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1alpha1/meta/capabilities":
			w.Write([]byte(`{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.0.1","maximumVersionExclusive":"99.0.0"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1alpha1/policies/policy-1":
			w.Write([]byte(`{"id":"policy-1","activeRevisionId":"revision-1"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1alpha1/policies/policy-1/active-revision":
			var body struct {
				ExpectedActiveRevisionID string `json:"expectedActiveRevisionId"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			expected = body.ExpectedActiveRevisionID
			w.Write([]byte(`{"id":"policy-1"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	var out bytes.Buffer
	if err := runNormalized([]string{"--server", server.URL, "policy", "revision", "activate", "policy-1", "revision-2"}, &out); err != nil {
		t.Fatal(err)
	}
	if expected != "revision-1" {
		t.Fatalf("expectedActiveRevisionId=%q", expected)
	}
}

func TestLocalRuntimeDiscoveryRequiresReadyLoopback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.Header().Set("X-OpenGuardrail-Service", "open-guardrail")
			w.Header().Set("X-OpenGuardrail-Instance-Id", "ogd_actual")
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPEN_GUARDRAIL_URL", "")
	dir := filepath.Join(home, ".open-guardrail", "local")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(`{"server":"`+server.URL+`","instanceId":"ogd_wrong"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := discoverLocalServer(); got != "" {
		t.Fatalf("discovered wrong instance: %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(`{"server":"`+server.URL+`","instanceId":"ogd_actual"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := defaultServerURL(); got != server.URL {
		t.Fatalf("discovery=%s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(`{"server":"http://example.com:8080"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := defaultServerURL(); got != "http://127.0.0.1:8080" {
		t.Fatalf("untrusted runtime=%s", got)
	}
}

func TestPublicUtilityContracts(t *testing.T) {
	t.Setenv("OPEN_GUARDRAIL_TOKEN", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"ready\":true}\n"))
	}))
	defer server.Close()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "-server", server.URL, "-format=json"}, "{\"ready\":true}\n"},
		{[]string{"--server=" + server.URL, "version", "-f", "plain"}, "{\n  \"ready\": true\n}\n"},
		{[]string{"-f=table", "capabilities", "--server", server.URL}, "ready  true\n"},
	} {
		var out bytes.Buffer
		if err := runNormalized(tc.args, &out); err != nil || out.String() != tc.want {
			t.Fatalf("%v: output %q err %v", tc.args, out.String(), err)
		}
	}
	for _, args := range [][]string{{}, {"--help"}, {"-f", "json", "audit", "list", "--help"}, {"workspace", "list", "--help", "--format=json"}} {
		var out bytes.Buffer
		if err := runNormalized(args, &out); err != nil || !strings.Contains(out.String(), "Usage:") || jsonRequested(args) != json.Valid(out.Bytes()) {
			t.Fatalf("%v: output %q err %v", args, out.String(), err)
		}
	}
	t.Setenv("OPEN_GUARDRAIL_URL", server.URL)
	for _, args := range [][]string{{"audit", "list", "--actor-id="}, {"audit", "list", "--limit", "101"}, {"workspace"}, {"status", "--server="}, {"status", "--format", "xml"}} {
		if err := runNormalized(args, &bytes.Buffer{}); commandExitCode(err) != exitUsage {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
