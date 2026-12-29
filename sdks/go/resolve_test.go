package guardrail_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	guardrail "github.com/alibaba/open-guardrail/sdks/go"
	"github.com/alibaba/open-guardrail/sdks/go/openapi"
)

func TestResolvePolicyUsesFreshScopedPOST(t *testing.T) {
	calls := 0
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/runtime/v1alpha1/workspaces/ws/policies:resolve" || r.URL.Query().Get("projectId") != "prj" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("X-Guardrail-CSRF") != "1" || r.Header.Get("Idempotency-Key") != "" {
			t.Fatal("expected CSRF header and no idempotency key")
		}
		var body struct {
			SceneKey  string
			Resources []openapi.ResourceReference
			ChangeSet map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SceneKey != "deploy" || len(body.Resources) != 1 || body.Resources[0].Id != "7" || body.ChangeSet["app"] != "checkout" {
			t.Fatalf("unexpected input: %+v %v", body, err)
		}
		switch calls {
		case 1:
			return jsonResp(http.StatusServiceUnavailable, nil), nil
		case 2:
			return jsonResp(200, map[string]any{"enabled": false}), nil
		}
		return jsonResp(200, map[string]any{
			"enabled": true, "enforcement": "ENFORCE", "policyId": "pol", "policyRevisionId": "rev",
			"selection": map[string]any{"source": "binding"},
		}), nil
	})}
	c, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(hc), guardrail.WithWorkspace("ws"), guardrail.WithProject("prj"), guardrail.WithMaxRetries(1))
	if err != nil {
		t.Fatal(err)
	}
	changes := json.RawMessage(`{"app":"checkout"}`)
	req := openapi.ResolvePolicyRequest{SceneKey: "deploy", Resources: &[]openapi.ResourceReference{{Kind: "application", Id: "7"}}, ChangeSet: &changes}
	opts := &guardrail.RequestOptions{IdempotencyKey: "unused"}
	out, err := c.ResolvePolicy(context.Background(), req, opts)
	if err != nil || out.Enabled || calls != 2 {
		t.Fatalf("unbound: %+v %v", out, err)
	}
	out, err = c.ResolvePolicy(context.Background(), req, opts)
	if err != nil || !out.Enabled || calls != 3 {
		t.Fatalf("expected a fresh lookup: %+v %v, calls: %d", out, err, calls)
	}
	if out.Enforcement == nil || *out.Enforcement != openapi.ENFORCE || out.PolicyRevisionId == nil || *out.PolicyRevisionId != "rev" || out.Selection == nil || out.Selection.Source != openapi.Binding {
		t.Fatalf("binding: %+v %v", out, err)
	}
}

func TestResolvePolicyErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   map[string]any
	}{
		{200, map[string]any{}},
		{200, map[string]any{"enabled": nil}},
		{404, map[string]any{"code": "NOT_FOUND", "message": "unknown scene"}},
	} {
		hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/runtime/v1alpha1/policies:resolve" {
				t.Fatal(r.URL)
			}
			return jsonResp(tc.status, tc.body), nil
		})}
		c, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(hc))
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.ResolvePolicy(context.Background(), openapi.ResolvePolicyRequest{SceneKey: "deploy"}, nil)
		if err == nil || out != nil {
			t.Fatalf("accepted %+v: %+v", tc, out)
		}
		if tc.status == 404 && !guardrail.IsAPIError(err, "NOT_FOUND") {
			t.Fatal(err)
		}
	}
}

func TestResolvePolicyResponseInvariants(t *testing.T) {
	const enabled = `"enabled":true,"policyId":"pol","policyRevisionId":"rev"`
	for _, tc := range []struct {
		name   string
		fields string
		valid  bool
	}{
		{"unbound", `"enabled":false`, true},
		{"scene default", enabled, true},
		{"active binding", enabled + `,"enforcement":"ENFORCE","selection":{"source":"binding","revisionMode":"active"}`, true},
		{"pinned binding", enabled + `,"enforcement":"AUDIT","selection":{"source":"binding","revisionMode":"pinned","revisionStatus":"PUBLISHED"}`, true},
		{"revision", enabled + `,"selection":{"source":"revision","revisionStatus":"DRAFT"}`, true},
		{"disabled with policy", `"enabled":false,"policyId":"pol"`, false},
		{"disabled with revision", `"enabled":false,"policyRevisionId":"rev"`, false},
		{"disabled with selection", `"enabled":false,"selection":{"source":"binding"}`, false},
		{"disabled with enforcement", `"enabled":false,"enforcement":"AUDIT"`, false},
		{"missing policy", `"enabled":true,"policyRevisionId":"rev"`, false},
		{"missing revision", `"enabled":true,"policyId":"pol"`, false},
		{"blank policy", `"enabled":true,"policyId":"  ","policyRevisionId":"rev"`, false},
		{"empty revision", `"enabled":true,"policyId":"pol","policyRevisionId":""`, false},
		{"unknown enforcement", enabled + `,"enforcement":"OTHER"`, false},
		{"missing source", enabled + `,"selection":{}`, false},
		{"unknown source", enabled + `,"selection":{"source":"other"}`, false},
		{"unknown mode", enabled + `,"selection":{"source":"binding","revisionMode":"other"}`, false},
		{"unknown status", enabled + `,"selection":{"source":"revision","revisionStatus":"other"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResp(http.StatusOK, json.RawMessage("{"+tc.fields+"}")), nil
			})}
			c, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(hc))
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.ResolvePolicy(context.Background(), openapi.ResolvePolicyRequest{SceneKey: "deploy"}, nil)
			if (err == nil) != tc.valid || (out != nil) != tc.valid {
				t.Fatalf("ResolvePolicy returned %+v, %v, want valid=%t", out, err, tc.valid)
			}
		})
	}
}
