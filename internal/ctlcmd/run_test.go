package ctlcmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testCapabilitiesResponse = `{"apiVersions":["v1alpha1"],"cli":{"minimumVersion":"0.1.0-alpha.0","maximumVersionExclusive":"0.2.0"},"features":[],"storage":{"supportLevel":"official-local","multiInstance":false}}`

func writeTestRun(w http.ResponseWriter, status string) {
	_, _ = fmt.Fprintf(w, `{"id":"run_1","status":%q,"deadlineAt":%d,"result":"PASS","decision":"ALLOW"}`,
		status, time.Now().Add(time.Hour).Unix())
}

func TestRunWaitStopsAtFinished(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		calls++
		if calls == 1 {
			writeTestRun(w, "OPEN")
			return
		}
		writeTestRun(w, "FINISHED")
	}))
	defer server.Close()

	var out bytes.Buffer
	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--interval", "1ms", "run_1"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("Run lookups=%d want 2", calls)
	}
	if !strings.Contains(out.String(), `"status":"FINISHED"`) {
		t.Fatalf("output=%s", out.String())
	}
}

func TestRunWaitReportsExpired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		writeTestRun(w, "EXPIRED")
	}))
	defer server.Close()

	var out bytes.Buffer
	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--interval", "1ms", "run_1"}, &out)
	if err == nil || commandExitCode(err) != exitGeneral || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("err=%v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("output=%s", out.String())
	}
}

func TestRunWaitTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		writeTestRun(w, "OPEN")
	}))
	defer server.Close()

	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--timeout", "20ms", "--interval", "5ms", "run_1"}, &bytes.Buffer{})
	if commandExitCode(err) != exitConnection {
		t.Fatalf("err=%v", err)
	}
}

func TestRunWaitDoesNotRetryAuthenticationFailure(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		calls++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"code":"UNAUTHENTICATED","traceId":"trace_1"}`)
	}))
	defer server.Close()

	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--interval", "1ms", "run_1"}, &bytes.Buffer{})
	if err == nil || commandExitCode(err) != exitAuthentication {
		t.Fatalf("err=%v", err)
	}
	if calls != 1 {
		t.Fatalf("Run lookups=%d want 1", calls)
	}
}

func TestRunWaitRetriesTransientServerError(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, `{"code":"UNAVAILABLE","traceId":"trace_1"}`)
			return
		}
		writeTestRun(w, "FINISHED")
	}))
	defer server.Close()

	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--interval", "1ms", "run_1"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("Run lookups=%d want 2", calls)
	}
}

func TestRunWaitRejectsInvalidFlags(t *testing.T) {
	for _, args := range [][]string{{"run", "wait", "--interval", "0", "run_1"}, {"run", "wait", "--timeout", "-1s", "run_1"}} {
		if err := runNormalized(args, &bytes.Buffer{}); err == nil || commandExitCode(err) != exitUsage {
			t.Fatalf("args=%v err=%v", args, err)
		}
	}
}

func TestRunWaitStopsAtRunDeadlineEvenWithLongerTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		// A stale OPEN response whose deadline already passed and whose later
		// reads fail must not keep the client waiting for the longer --timeout.
		_, _ = fmt.Fprintf(w, `{"id":"run_1","status":"OPEN","deadlineAt":%d}`, time.Now().Add(-time.Minute).Unix())
	}))
	defer server.Close()

	started := time.Now()
	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--timeout", "10s", "--interval", "1ms", "run_1"}, &bytes.Buffer{})
	if err == nil || commandExitCode(err) != exitGeneral || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err=%v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("waited %s past the Run deadline", elapsed)
	}
}

func TestRunWaitStopsAfterContactTimeout(t *testing.T) {
	previous := waitContactTimeout
	waitContactTimeout = 50 * time.Millisecond
	t.Cleanup(func() { waitContactTimeout = previous })

	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"code":"UNAVAILABLE","traceId":"trace_1"}`)
	}))
	defer server.Close()

	started := time.Now()
	err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--interval", "1ms", "run_1"}, &bytes.Buffer{})
	// The last lookup may consume the remaining contact budget before the
	// 503 response arrives. Both outcomes must still stop bounded retries.
	if err == nil || (commandExitCode(err) != exitServerRejected && commandExitCode(err) != exitConnection) {
		t.Fatalf("err=%v", err)
	}
	if calls.Load() < 2 {
		t.Fatalf("Run lookups=%d want retries before giving up", calls.Load())
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("contact retries took %s", elapsed)
	}
}

func TestRunWaitRetriesTooManyRequests(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1alpha1/meta/capabilities" {
			_, _ = fmt.Fprint(w, testCapabilitiesResponse)
			return
		}
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = fmt.Fprint(w, `{"code":"RATE_LIMITED","traceId":"trace_1"}`)
			return
		}
		writeTestRun(w, "FINISHED")
	}))
	defer server.Close()

	if err := runNormalized([]string{"-f", "json", "run", "wait", "--server", server.URL,
		"--interval", "1ms", "run_1"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("Run lookups=%d want 2", calls)
	}
}
