package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contract "github.com/alibaba/open-guardrail/api/openapi"
	"github.com/alibaba/open-guardrail/internal/adapters/storage"
	runapp "github.com/alibaba/open-guardrail/internal/application/run"
)

func TestGeneratedRequestErrorReportsSafeReasons(t *testing.T) {
	secret := errors.New("private-input-value")
	for _, tt := range []struct {
		name, parameter, reason string
		err                     error
	}{
		{"header", "Idempotency-Key", "required header is missing", &contract.RequiredHeaderError{ParamName: "Idempotency-Key", Err: secret}},
		{"query", "limit", "required query parameter is missing", &contract.RequiredParamError{ParamName: "limit"}},
		{"format", "before", "invalid parameter format", &contract.InvalidParamFormatError{ParamName: "before", Err: secret}},
		{"multiple", "Idempotency-Key", "expected exactly one value, got 2", &contract.TooManyValuesForParamError{ParamName: "Idempotency-Key", Count: 2}},
		{"json", "filter", "parameter cannot be decoded as JSON", &contract.UnmarshalingParamError{ParamName: "filter", Err: secret}},
		{"cookie", "session", "cookie parameter cannot be unescaped", &contract.UnescapedCookieParamError{ParamName: "session", Err: secret}},
		{"unknown", "", "request parameter validation failed", secret},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			s := &server{options: Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}}
			handler := withTraceID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Pattern = "POST /runs/{runId}/submissions"
				s.generatedRequestError(w, r, fmt.Errorf("private-wrapper: %w", tt.err))
			}))
			r := httptest.NewRequest("POST", "/runs/private-run/submissions?secret=private-query", strings.NewReader("private-body"))
			r.Header.Set("Authorization", "Bearer private-token")
			r.Header.Set("Cookie", "session=private-cookie")
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, r)
			var problem contract.Error
			if err := json.Unmarshal(out.Body.Bytes(), &problem); err != nil {
				t.Fatal(err)
			}
			message := "Invalid request"
			if tt.parameter != "" {
				message = "Invalid parameter " + tt.parameter + ": " + tt.reason
			}
			if out.Code != 400 || problem.Code != "INVALID_ARGUMENT" || problem.Message != message {
				t.Fatalf("unexpected error: %d %s", out.Code, out.Body)
			}
			var record map[string]any
			if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
				t.Fatal(err)
			}
			if record["parameter"] != tt.parameter || record["reason"] != tt.reason || record["route"] != "POST /runs/{runId}/submissions" || record["level"] != "WARN" || record["trace_id"] != problem.TraceId || problem.TraceId != out.Header().Get(traceIDHeader) || problem.TraceId == "" {
				t.Fatalf("uncorrelated validation log: %v", record)
			}
			if strings.Contains(logs.String()+out.Body.String(), "private-") {
				t.Fatal("request values or raw errors leaked")
			}
		})
	}
}

func TestGeneratedRouterParameterDiagnostics(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, parameter, reason string
		headers                               []string
	}{
		{"missing-header", "POST", "/runtime/v1alpha1/runs/run_private/submissions", "Idempotency-Key", "required header is missing", nil},
		{"duplicate-header", "POST", "/runtime/v1alpha1/runs/run_private/submissions", "Idempotency-Key", "expected exactly one value, got 2", []string{"private-first", "private-second"}},
		{"invalid-query", "GET", "/api/v1alpha1/runs/run_private/submissions?before=private-invalid", "before", "invalid parameter format", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			handler := New(checker{}, Options{ModelRuns: runapp.New(&storage.Runs{}), Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
			r := httptest.NewRequest(tt.method, tt.path, strings.NewReader("private-body"))
			for _, value := range tt.headers {
				r.Header.Add("Idempotency-Key", value)
			}
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, r)
			var problem contract.Error
			if err := json.Unmarshal(out.Body.Bytes(), &problem); err != nil || out.Code != 400 || problem.Code != "INVALID_ARGUMENT" || !strings.Contains(problem.Message, tt.parameter+": "+tt.reason) {
				t.Fatalf("unexpected error: %d %s", out.Code, out.Body)
			}
			decoder := json.NewDecoder(&logs)
			var validation, access map[string]any
			if err := decoder.Decode(&validation); err != nil {
				t.Fatal(err)
			}
			if err := decoder.Decode(&access); err != nil {
				t.Fatal(err)
			}
			if validation["parameter"] != tt.parameter || validation["reason"] != tt.reason || validation["trace_id"] != problem.TraceId || access["trace_id"] != problem.TraceId || validation["route"] != access["route"] || validation["route"] == "" {
				t.Fatalf("diagnostic and access logs do not match: %v %v", validation, access)
			}
			if strings.Contains(out.Body.String()+fmt.Sprint(validation)+fmt.Sprint(access), "private-") || strings.Contains(fmt.Sprint(validation)+fmt.Sprint(access), "run_private") {
				t.Fatal("router leaked request values")
			}
		})
	}
	// A logger is optional, including on the early router rejection path.
	handler := New(checker{}, Options{ModelRuns: runapp.New(&storage.Runs{})})
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest("POST", "/runtime/v1alpha1/runs/run_private/submissions", nil))
	if out.Code != 400 || !strings.Contains(out.Body.String(), "Idempotency-Key") {
		t.Fatalf("missing diagnostics without a logger: %s", out.Body)
	}
}
