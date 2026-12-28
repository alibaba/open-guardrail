package localdaemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestReadinessRequiresServiceIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	if Ready(t.Context(), server.URL) {
		t.Fatal("accepted a plain 200 without service identity")
	}
}

type unexpectedProbe struct{ t *testing.T }

func (p unexpectedProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	p.t.Errorf("unexpected implicit probe: %s", r.URL)
	return nil, context.Canceled
}

func TestResolveWithoutDaemonDoesNotProbeDefaultPort(t *testing.T) {
	original := http.DefaultTransport
	http.DefaultTransport = unexpectedProbe{t}
	t.Cleanup(func() { http.DefaultTransport = original })
	manager := &Manager{Dir: t.TempDir()}
	if got, err := manager.Resolve(t.Context(), "http://127.0.0.1:8080", false, false); err == nil || got != "" {
		t.Fatalf("implicit resolution: %q err=%v", got, err)
	}
}

func TestStatusRejectsStaleProcess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-OpenGuardrail-Service", "open-guardrail")
		w.Header().Set("X-OpenGuardrail-Instance-Id", "one")
	}))
	defer server.Close()
	manager := &Manager{Dir: t.TempDir(), lookupStart: func(int) string { return "new" }}
	value := Runtime{Server: server.URL, InstanceID: "one", PID: os.Getpid(), ProcessStart: "stale"}
	if err := WriteJSON(filepath.Join(manager.Dir, "runtime.json"), value); err != nil {
		t.Fatal(err)
	}
	if _, ready, err := manager.Status(); err != nil || ready {
		t.Fatalf("stale process: ready=%v err=%v", ready, err)
	}
}

func TestExplicitEndpointNeverFallsBackOrStartsDaemon(t *testing.T) {
	for _, origin := range []string{"https://127.0.0.1:8080", "http://localhost:8080",
		"http://192.0.2.1:8080", "http://user:secret@127.0.0.1:8080", "http://127.0.0.1:8080/path"} {
		if _, err := ValidateURL(origin); err == nil {
			t.Fatalf("unsupported local endpoint accepted: %s", origin)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	manager := &Manager{Dir: filepath.Join(t.TempDir(), "state")}
	if _, err := manager.Resolve(context.Background(), server.URL, true, true); err == nil {
		t.Fatal("explicit unhealthy endpoint silently fell back")
	}
	_, ready, err := manager.Status()
	if err != nil || ready {
		t.Fatalf("explicit failure started a managed service: ready=%v err=%v", ready, err)
	}
}
