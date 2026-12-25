package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alibaba/open-guardrail/extension/resource"
	"github.com/alibaba/open-guardrail/internal/adapters/storage"
	runapp "github.com/alibaba/open-guardrail/internal/application/run"
	"github.com/alibaba/open-guardrail/internal/application/spec"
	"github.com/alibaba/open-guardrail/internal/config"
)

func TestSceneFallbackLifecycle(t *testing.T) {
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
	call := func(method, path, key string, body any, status int, dst any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://example.com"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Guardrail-CSRF", "1")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		if dst != nil {
			if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
				t.Fatal(err)
			}
		}
	}
	const scene = "/api/v1alpha1/scenes/recovery"
	const fallback = scene + "/default-policy"
	call("POST", scene+":initialize", "invalid", map[string]any{
		"name": "Recovery", "defaultPolicyName": "Initial", "yaml": sampleHTTPSpec, "setAsDefault": nil,
	}, 400, nil)
	init := map[string]any{"name": "Recovery", "defaultPolicyName": "Initial", "yaml": sampleHTTPSpec, "setAsDefault": false}
	var created, replay spec.InitializedScene
	call("POST", scene+":initialize", "init", init, 201, &created)
	id := created.Policy.ID
	if id == "" || created.Scene.DefaultPolicyID != nil || created.Policy.ActiveRevisionID == nil ||
		*created.Policy.ActiveRevisionID != created.Revision.ID || created.Revision.Status != "PUBLISHED" {
		t.Fatal("expected an active first revision without a Scene fallback")
	}
	call("POST", scene+":initialize", "init", init, 200, &replay)
	if replay.Policy.ID != id || replay.Scene.DefaultPolicyID != nil {
		t.Fatal("retry changed initial Policy or fallback")
	}
	init["setAsDefault"] = true
	call("POST", scene+":initialize", "init", init, 409, nil)
	call("POST", scene+":initialize", "other", init, 409, nil)
	check := func(resourceID, want string) {
		t.Helper()
		var result runapp.CheckActionResult
		call("POST", "/runtime/v1alpha1/actions:check", "", map[string]any{
			"sceneKey": "recovery", "businessId": "release-" + resourceID,
			"resources": []map[string]string{{"kind": "application", "id": resourceID}},
			"changeSet": map[string]string{"applicationId": resourceID},
		}, 200, &result)
		if result.Outcome != want {
			t.Fatalf("resource %s: got %s, want %s", resourceID, result.Outcome, want)
		}
		if want == "NOT_ENABLED" {
			if result.Run != nil || result.SubmissionCredential != nil || result.Replayed {
				t.Fatal("disabled check returned an assessment")
			}
		} else if result.Run == nil || result.Run.PolicyID != id {
			t.Fatal("wrong Policy selected")
		}
	}
	check("7", "NOT_ENABLED")
	call("PUT", scene+"/bindings/application/7", "", map[string]string{"policyId": id}, 200, nil)
	check("7", "NEED_EVIDENCE")
	check("8", "NOT_ENABLED")
	restore := map[string]any{"policyId": id, "expectedDefaultPolicyId": nil}
	call("PUT", fallback, "", restore, 200, nil)
	check("8", "NEED_EVIDENCE")
	for _, invalid := range []map[string]any{
		{"expectedDefaultPolicyId": id}, {"policyId": nil},
		{"policyId": "", "expectedDefaultPolicyId": id},
		{"policyId": nil, "expectedDefaultPolicyId": id, "extra": true},
	} {
		call("PUT", fallback, "", invalid, 400, nil)
	}
	clearDefault := map[string]any{"policyId": nil, "expectedDefaultPolicyId": id}
	call("PUT", fallback, "", map[string]any{"policyId": nil, "expectedDefaultPolicyId": "stale"}, 409, nil)
	var cleared spec.SceneModel
	call("PUT", fallback, "", clearDefault, 200, &cleared)
	if cleared.DefaultPolicyID != nil {
		t.Fatal("cleared Scene still has a fallback")
	}
	call("PUT", fallback, "", clearDefault, 409, nil)
	call("POST", scene+":initialize", "after-clear", init, 409, nil)
	check("7", "NEED_EVIDENCE")
	check("8", "NOT_ENABLED")
	call("PUT", fallback, "", restore, 200, nil)
	check("8", "NEED_EVIDENCE")
}

func TestActionCheckHTTPConfigurationAndCredentialReplay(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, config.Config{DataDir: t.TempDir(), Database: config.Database{Driver: "sqlite"}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runs := runapp.New(store.Runs()).WithScenePlugins(func(ctx context.Context, scope runapp.Scope, scene string) (runapp.ScenePlugins, error) {
		_, err := store.Specs().GetSceneModel(ctx, spec.Scope{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}, scene)
		if errors.Is(err, spec.ErrNotFound) {
			return runapp.ScenePlugins{}, runapp.ErrNotFound
		}
		if err != nil {
			return runapp.ScenePlugins{}, err
		}
		return runapp.ScenePlugins{}, nil
	})
	handler := New(store, Options{Origin: "http://example.com", TrustedOperatorNamespace: "example", ModelSpecs: spec.New(store.Specs()), ModelRuns: runs})
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "http://example.com"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Guardrail-CSRF", "1")
		r.Header.Set("X-Operator", "100001")
		r.Header.Set("Idempotency-Key", "init")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/api/v1alpha1/scenes/recovery:initialize", map[string]any{"name": "Recovery", "defaultPolicyName": "default", "yaml": sampleHTTPSpec}); w.Code != 201 {
		t.Fatalf("init: %d %s", w.Code, w.Body)
	}
	body := map[string]any{"sceneKey": "recovery", "resources": []map[string]string{{"kind": "app", "id": "7"}}, "businessId": "release-1", "changeSet": map[string]any{}}
	body["sceneKey"] = "missing"
	if w := call("POST", "/runtime/v1alpha1/actions:check", body); w.Code != 404 || !strings.Contains(w.Body.String(), "Scene not found") {
		t.Fatalf("missing Scene: %d %s", w.Code, w.Body)
	}
	body["sceneKey"] = "recovery"
	w := call("POST", "/runtime/v1alpha1/workspaces/default/actions:check", body)
	var first runapp.CheckActionResult
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil || w.Code != 200 || first.Outcome != "NEED_EVIDENCE" || first.SubmissionCredential == nil || first.Run == nil || first.Run.CreatedBy != "100001" || first.PolicyRevision == nil {
		t.Fatalf("first: %d %s %v", w.Code, w.Body, err)
	}
	if w.Header().Get("Cache-Control") != "no-store" || first.SubmissionURL != "/runtime/v1alpha1/runs/"+first.Run.ID+"/submissions" {
		t.Fatalf("unsafe response: %+v %v", first, w.Header())
	}
	for _, auth := range []struct {
		name    string
		handler http.Handler
		status  int
	}{
		{"local-run-token", New(store, Options{Origin: "http://example.com", ModelRuns: runs}), 401},
		{"trusted-operator-required", handler, 400},
	} {
		t.Run(auth.name, func(t *testing.T) {
			data, _ := json.Marshal(body)
			r := httptest.NewRequest("POST", "http://example.com/runtime/v1alpha1/actions:check", bytes.NewReader(data))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Guardrail-CSRF", "1")
			r.Header.Set("Authorization", "Bearer "+first.SubmissionCredential.Token)
			w := httptest.NewRecorder()
			auth.handler.ServeHTTP(w, r)
			if w.Code != auth.status {
				t.Fatalf("Run credential changed caller authentication: %d %s", w.Code, w.Body)
			}
		})
	}
	w = call("POST", "/runtime/v1alpha1/actions:check", body)
	var replay runapp.CheckActionResult
	if json.Unmarshal(w.Body.Bytes(), &replay) != nil || w.Code != 200 || !replay.Replayed || replay.Run.ID != first.Run.ID || replay.SubmissionCredential != nil {
		t.Fatalf("replay: %d %s", w.Code, w.Body)
	}
	body["actorId"] = "forged"
	if w := call("POST", "/runtime/v1alpha1/actions:check", body); w.Code != 400 {
		t.Fatalf("accepted body actor: %d %s", w.Code, w.Body)
	}
	delete(body, "actorId")
	specScope := spec.Scope{WorkspaceID: "default", ProjectID: "default", ActorID: "100001", Unrestricted: true}
	specs := spec.New(store.Specs())
	other, _, err := specs.CreatePolicy(ctx, specScope, "recovery", "other", "other-policy")
	if err != nil {
		t.Fatal(err)
	}
	otherRev, _, err := specs.PublishPolicyRevision(ctx, specScope, other.ID, strings.Replace(sampleHTTPSpec, "name: recovery", "name: other", 1), "other-revision", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := specs.ActivatePolicyRevision(ctx, specScope, other.ID, otherRev.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: resource.Reference{Kind: "app", ID: "8"}, PolicyID: other.ID}); err != nil {
		t.Fatal(err)
	}
	body["resources"] = []map[string]string{{"kind": "app", "id": "8"}}
	w = call("POST", "/runtime/v1alpha1/actions:check", body)
	var reassessed runapp.CheckActionResult
	if err := json.Unmarshal(w.Body.Bytes(), &reassessed); err != nil || w.Code != 200 || reassessed.Outcome != "NEED_EVIDENCE" || reassessed.Replayed || reassessed.SubmissionCredential == nil || reassessed.Run == nil || reassessed.Run.ID == first.Run.ID || reassessed.Run.PolicyID != other.ID {
		t.Fatalf("expected fresh assessment for new policy: status=%d err=%v", w.Code, err)
	}
	unknown := New(store, Options{Origin: "http://example.com"})
	r := httptest.NewRequest("POST", "http://example.com/runtime/v1alpha1/actions:check", nil)
	w = httptest.NewRecorder()
	unknown.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("unconfigured API exposed generated validation: %d", w.Code)
	}
}

func TestResolvePolicyHTTP(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, config.Config{DataDir: t.TempDir(), Database: config.Database{Driver: "sqlite"}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runs := runapp.New(store.Runs()).WithScenePlugins(func(ctx context.Context, scope runapp.Scope, scene string) (runapp.ScenePlugins, error) {
		_, err := store.Specs().GetSceneModel(ctx, spec.Scope{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}, scene)
		if errors.Is(err, spec.ErrNotFound) {
			return runapp.ScenePlugins{}, runapp.ErrNotFound
		}
		if err != nil {
			return runapp.ScenePlugins{}, err
		}
		return runapp.ScenePlugins{}, nil
	})
	handler := New(store, Options{Origin: "http://example.com", TrustedOperatorNamespace: "example", ModelSpecs: spec.New(store.Specs()), ModelRuns: runs})
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			data, _ := json.Marshal(body)
			reader = bytes.NewReader(data)
		} else {
			reader = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, "http://example.com"+path, reader)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Guardrail-CSRF", "1")
		r.Header.Set("X-Operator", "100001")
		r.Header.Set("Idempotency-Key", "init")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	wInit := call("POST", "/api/v1alpha1/scenes/recovery:initialize", map[string]any{
		"name": "Recovery", "defaultPolicyName": "default", "yaml": sampleHTTPSpec, "setAsDefault": false,
	})
	if wInit.Code != 201 {
		t.Fatalf("init: %d %s", wInit.Code, wInit.Body)
	}
	var created spec.InitializedScene
	if err := json.Unmarshal(wInit.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Missing Scene -> 404.
	if w := call("POST", "/runtime/v1alpha1/policies:resolve", map[string]any{"sceneKey": "missing"}); w.Code != 404 {
		t.Fatalf("missing scene: %d %s", w.Code, w.Body)
	}
	// Invalid payloads -> 400.
	for _, bad := range []map[string]any{
		{},
		{"sceneKey": "recovery", "resources": []any{}},
		{"sceneKey": "recovery", "unknownField": true},
	} {
		if w := call("POST", "/runtime/v1alpha1/policies:resolve", bad); w.Code != 400 {
			t.Fatalf("bad body %v: got %d %s", bad, w.Code, w.Body)
		}
	}

	// Unbound resource without default -> 200 enabled=false, Cache-Control: no-store.
	w := call("POST", "/runtime/v1alpha1/workspaces/default/policies:resolve", map[string]any{
		"sceneKey":  "recovery",
		"resources": []map[string]string{{"kind": "application", "id": "7"}},
	})
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Trace-ID") == "" {
		t.Fatalf("disabled resolve headers/status: %d %v %s", w.Code, w.Header(), w.Body)
	}
	var res runapp.ResolvePolicyResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Enabled || res.Enforcement != "" {
		t.Fatalf("disabled resolve body: %+v %v", res, err)
	}

	// Bind application 7 as ENFORCE -> 200 enabled=true, enforcement=ENFORCE.
	if wBind := call("PUT", "/api/v1alpha1/scenes/recovery/bindings/application/7", map[string]any{
		"policyId": created.Policy.ID, "enforcement": "ENFORCE",
	}); wBind.Code != 200 {
		t.Fatalf("bind: %d %s", wBind.Code, wBind.Body)
	}
	w = call("POST", "/runtime/v1alpha1/policies:resolve", map[string]any{
		"sceneKey":  "recovery",
		"resources": []map[string]string{{"kind": "application", "id": "7"}},
	})
	if w.Code != 200 {
		t.Fatalf("enabled resolve: %d %s", w.Code, w.Body)
	}
	res = runapp.ResolvePolicyResult{}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || !res.Enabled || res.Enforcement != "ENFORCE" || res.PolicyID != created.Policy.ID || res.PolicyRevisionID != created.Revision.ID || res.Selection == nil || res.Selection.Source != "binding" {
		t.Fatalf("enabled resolve body: %+v %v", res, err)
	}

	// Verify no Run was created.
	wRuns := call("GET", "/runtime/v1alpha1/runs", nil)
	if wRuns.Code != 200 || !strings.Contains(wRuns.Body.String(), `"items":[]`) {
		t.Fatalf("resolve must not create runs: %d %s", wRuns.Code, wRuns.Body)
	}

	// Hidden when ModelRuns is nil.
	rHidden := httptest.NewRequest("POST", "http://example.com/runtime/v1alpha1/policies:resolve", nil)
	rHidden.Header.Set("X-Operator", "100001")
	wHidden := httptest.NewRecorder()
	New(store, Options{Origin: "http://example.com", TrustedOperatorNamespace: "example", ModelSpecs: spec.New(store.Specs())}).ServeHTTP(wHidden, rHidden)
	if wHidden.Code != 404 {
		t.Fatalf("hidden policies:resolve returned %d", wHidden.Code)
	}
}
