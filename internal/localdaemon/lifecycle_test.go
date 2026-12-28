//go:build linux || darwin

package localdaemon

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run the test executable as a real managed child without a separately built binary.
func TestDaemonProcessHelper(t *testing.T) {
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 || args[1] != "serve" {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{
		"msg": "server ready", "url": "http://" + listener.Addr().String(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-OpenGuardrail-Service", "open-guardrail")
		w.Header().Set("X-OpenGuardrail-Instance-Id", os.Getenv("OPEN_GUARDRAIL_INSTANCE_ID"))
		w.WriteHeader(http.StatusOK)
	})); err != nil {
		t.Fatal(err)
	}
}

func TestStartProtectsLiveDaemon(t *testing.T) {
	pid := os.Getpid()
	start := processStart(pid)
	if start == "" {
		t.Fatal("cannot identify test process")
	}
	for _, tc := range []struct {
		name, recordedID, service, instance, wantErr string
		lookupFailed                                 bool
	}{
		{"pre-upgrade", "", "", "", "still running but not ready", false},
		{"matching instance", "one", "open-guardrail", "one", "", true},
		{"wrong instance", "one", "open-guardrail", "two", "cannot verify", true},
		{"missing recorded ID", "", "open-guardrail", "one", "cannot verify", true},
		{"missing service", "one", "", "one", "cannot verify", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.service != "" {
					w.Header().Set("X-OpenGuardrail-Service", tc.service)
				}
				if tc.instance != "" {
					w.Header().Set("X-OpenGuardrail-Instance-Id", tc.instance)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			manager := &Manager{Dir: t.TempDir()}
			if tc.lookupFailed {
				manager.lookupStart = func(int) string { return "" }
			}
			record := Runtime{Server: server.URL, InstanceID: tc.recordedID, PID: pid, ProcessStart: start}
			path := filepath.Join(manager.Dir, "runtime.json")
			if err := WriteJSON(path, record); err != nil {
				t.Fatal(err)
			}
			if _, ready, err := manager.Status(); err != nil || ready != (tc.wantErr == "") {
				t.Fatalf("ready=%v err=%v", ready, err)
			}
			got, err := manager.Start(t.Context(), filepath.Join(manager.Dir, "must-not-start"), "")
			if tc.wantErr == "" {
				if err != nil || got != record {
					t.Fatalf("expected reuse, got %+v err=%v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected %q, got %v", tc.wantErr, err)
			} else if tc.lookupFailed && !strings.Contains(err.Error(), path) {
				t.Fatalf("missing runtime path in start error: %v", err)
			}
			var saved Runtime
			if err := ReadJSON(path, &saved); err != nil || saved != record {
				t.Fatalf("runtime changed: %+v err=%v", saved, err)
			}
		})
	}
}

func TestManagedDaemonStartReuseAndStop(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "open-guardrail")
	quoted := "'" + strings.ReplaceAll(executable, "'", "'\"'\"'") + "'"
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec "+quoted+" -test.run='^TestDaemonProcessHelper$' -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{Dir: filepath.Join(t.TempDir(), "local")}
	t.Cleanup(func() {
		if err := manager.Stop(); err != nil {
			t.Errorf("cleanup managed daemon: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dataDir := filepath.Join(manager.Dir, "data")
	started, err := manager.Start(ctx, binary, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if started.InstanceID == "" || started.PID <= 0 || started.ProcessStart == "" || started.Executable != binary || started.DataDir != dataDir {
		t.Fatalf("incomplete managed runtime: %+v", started)
	}
	if recorded, ready, err := manager.Status(); err != nil || !ready || recorded != started {
		t.Fatalf("started daemon is not ready or recorded: %+v %v %v", recorded, ready, err)
	}
	if reused, err := manager.Start(ctx, binary, dataDir); err != nil || reused != started {
		t.Fatalf("start did not reuse the existing daemon: %+v %v", reused, err)
	}
	if _, err := manager.Start(ctx, binary, filepath.Join(manager.Dir, "other-data")); err == nil {
		t.Fatal("start accepted a different data directory for the existing daemon")
	}
	unknown := &Manager{Dir: manager.Dir, lookupStart: func(int) string { return "" }}
	if err := unknown.Stop(); err == nil || !strings.Contains(err.Error(), "refusing to signal") {
		t.Fatalf("stop without process identity: %v", err)
	} else if !strings.Contains(err.Error(), filepath.Join(manager.Dir, "runtime.json")) {
		t.Fatalf("missing runtime path in stop error: %v", err)
	}
	if got, err := unknown.Resolve(ctx, "", false, true); err != nil || got != started.Server {
		t.Fatalf("lost managed daemon after lookup failure: %q err=%v", got, err)
	}
	mismatch := started
	mismatch.InstanceID += "_wrong"
	if err := WriteJSON(filepath.Join(manager.Dir, "runtime.json"), mismatch); err != nil {
		t.Fatal(err)
	}
	if _, ready, err := manager.Status(); err != nil || ready {
		t.Fatalf("wrong instance: ready=%v err=%v", ready, err)
	}
	if got, err := manager.Resolve(ctx, "", false, false); err == nil || got != "" {
		t.Fatalf("resolved wrong instance: %q err=%v", got, err)
	}
	// A change in identity format during shutdown must not remove runtime.json.
	lookups := 0
	stopping := &Manager{Dir: manager.Dir, lookupStart: func(pid int) string {
		lookups++
		if lookups == 2 {
			if strings.HasPrefix(started.ProcessStart, "proc:") {
				return "ps fallback"
			}
			return "proc:boot:123"
		}
		return processStart(pid)
	}}
	if err := stopping.Stop(); err != nil {
		t.Fatal(err)
	}
	if lookups < 3 {
		t.Fatal("stop assumed exit on an inconclusive lookup")
	}
	if Ready(ctx, started.Server) {
		t.Fatal("stopped daemon still serves readiness")
	}
	if state := unknown.processState(started); state != processGone {
		t.Fatalf("exited daemon still blocks restart: %v", state)
	}
	if _, err := os.Stat(filepath.Join(manager.Dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatalf("stop did not remove runtime state: %v", err)
	}
	if err := manager.Stop(); err != nil {
		t.Fatalf("second stop is not idempotent: %v", err)
	}
}
