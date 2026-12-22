package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alibaba/open-guardrail/internal/adapters/storage"
	runapp "github.com/alibaba/open-guardrail/internal/application/run"
	"github.com/alibaba/open-guardrail/internal/application/spec"
	"github.com/alibaba/open-guardrail/internal/config"
)

func TestBindingAndRunEnforcementHTTP(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, config.Config{DataDir: t.TempDir(), Database: config.Database{Driver: "sqlite"}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runs := runapp.New(store.Runs()).WithScenePlugins(func(context.Context, runapp.Scope, string) (runapp.ScenePlugins, error) {
		return runapp.ScenePlugins{}, nil
	})
	handler := New(store, Options{Origin: "http://example.com", ModelSpecs: spec.New(store.Specs()), ModelRuns: runs})

	call := func(method, path, key, bearer string, body any, status int, dst any) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(data)
		} else {
			reader = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, "http://example.com"+path, reader)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet && bearer == "" {
			r.Header.Set("X-Guardrail-CSRF", "1")
		}
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		if dst != nil {
			if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
				t.Fatal(err)
			}
		}
	}

	var init spec.InitializedScene
	call("POST", "/api/v1alpha1/scenes/recovery:initialize", "init-1", "", map[string]any{
		"name": "Recovery", "defaultPolicyName": "Standard", "yaml": sampleHTTPSpec, "setAsDefault": false,
	}, 201, &init)

	// Reject unknown enforcement value on PutBinding.
	call("PUT", "/api/v1alpha1/scenes/recovery/bindings/application/7", "", "", map[string]any{
		"policyId": init.Policy.ID, "enforcement": "SHADOW",
	}, 400, nil)

	// Bind app 7 as AUDIT.
	var binding spec.Binding
	call("PUT", "/api/v1alpha1/scenes/recovery/bindings/application/7", "", "", map[string]any{
		"policyId": init.Policy.ID, "enforcement": "AUDIT",
	}, 200, &binding)
	if binding.Enforcement != "AUDIT" {
		t.Fatalf("binding enforcement=%q", binding.Enforcement)
	}

	// CheckAction for app 7 creates an OPEN AUDIT Run.
	var check1 runapp.CheckActionResult
	call("POST", "/runtime/v1alpha1/actions:check", "", "", map[string]any{
		"sceneKey": "recovery", "businessId": "deploy-7",
		"resources": []map[string]string{{"kind": "application", "id": "7"}},
		"changeSet": map[string]int{"batch": 1},
	}, 200, &check1)
	if check1.Outcome != "NEED_EVIDENCE" || check1.Enforcement != "AUDIT" || check1.Run == nil || check1.Run.Enforcement != "AUDIT" || check1.SubmissionCredential == nil {
		t.Fatalf("check1=%+v", check1)
	}

	// Submit BLOCKED snapshot -> CheckAction returns DENY + AUDIT.
	call("POST", check1.SubmissionURL, "sub-1", check1.SubmissionCredential.Token, map[string]any{
		"baseSubmissionNo": 0, "finishRun": true, "verdict": "BLOCKED", "summary": "risk",
		"checks": []map[string]any{{
			"checkId": "readiness", "verdict": "BLOCKED", "summary": "bad",
			"evidence": []map[string]any{{
				"requirementId": "health", "observedAt": "2026-12-19T00:00:00Z",
				"querySummary": "q", "resultSummary": "bad",
			}},
		}},
	}, 201, nil)

	var check2 runapp.CheckActionResult
	call("POST", "/runtime/v1alpha1/actions:check", "", "", map[string]any{
		"sceneKey": "recovery", "businessId": "deploy-7",
		"resources": []map[string]string{{"kind": "application", "id": "7"}},
		"changeSet": map[string]int{"batch": 1},
	}, 200, &check2)
	if check2.Outcome != "DENY" || check2.Enforcement != "AUDIT" || !check2.Replayed || check2.Run == nil || check2.Run.Enforcement != "AUDIT" {
		t.Fatalf("check2=%+v", check2)
	}

	// Filter runs by enforcement=AUDIT vs ENFORCE and reject invalid filter.
	call("GET", "/api/v1alpha1/runs?enforcement=INVALID", "", "", nil, 400, nil)
	var auditPage struct {
		Items []runapp.PolicyRunSummary `json:"items"`
		Total *int64                    `json:"total"`
	}
	call("GET", "/api/v1alpha1/runs?enforcement=AUDIT&includeTotal=true", "", "", nil, 200, &auditPage)
	if len(auditPage.Items) != 1 || auditPage.Items[0].Enforcement != "AUDIT" || auditPage.Total == nil || *auditPage.Total != 1 {
		t.Fatalf("auditPage=%+v", auditPage)
	}
	var enforcePage struct {
		Items []runapp.PolicyRunSummary `json:"items"`
		Total *int64                    `json:"total"`
	}
	call("GET", "/runtime/v1alpha1/runs?enforcement=ENFORCE&includeTotal=true", "", "", nil, 200, &enforcePage)
	if len(enforcePage.Items) != 0 || enforcePage.Total == nil || *enforcePage.Total != 0 {
		t.Fatalf("enforcePage=%+v", enforcePage)
	}
}
