package guardrail_test

import (
	"context"
	"net/http"
	"testing"

	guardrail "github.com/alibaba/open-guardrail/sdks/go"
	"github.com/alibaba/open-guardrail/sdks/go/openapi"
)

func TestCheckActionEnforcementHelpersAndFailClosed(t *testing.T) {
	deniedRun := func() openapi.PolicyRun {
		r := allowedRun()
		bid := "release"
		r.BusinessId = &bid
		res := openapi.BLOCKED
		dec := openapi.DENY
		r.Result = &res
		r.Decision = &dec
		fid := "sub-final"
		r.FinalSubmissionId = &fid
		return r
	}
	finalSub := func(runID string) map[string]any {
		return map[string]any{
			"id": "sub-final", "runId": runID, "submissionNo": 1, "baseSubmissionNo": 0,
			"verdict": "BLOCKED", "summary": "risk", "finishRun": true, "createdAt": 1000,
			"snapshot": map[string]any{
				"baseSubmissionNo": 0, "finishRun": true, "verdict": "BLOCKED", "summary": "risk", "checks": []any{},
			},
		}
	}

	t.Run("deny with AUDIT is audit deny and non-blocking", func(t *testing.T) {
		r := deniedRun()
		client, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return jsonResp(200, map[string]any{
				"outcome": "DENY", "replayed": true, "enforcement": "AUDIT",
				"run": r, "finalSubmission": finalSub(r.Id),
			}), nil
		})}))
		if err != nil {
			t.Fatal(err)
		}
		out, err := client.CheckAction(context.Background(), guardrail.CheckActionRequest{SceneKey: "deploy", BusinessID: "release"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !out.IsDenied() || out.EffectiveEnforcement() != openapi.AUDIT || !out.IsAuditDeny() || out.ShouldBlock() {
			t.Fatalf("unexpected audit deny helpers: %+v", out)
		}
	})

	t.Run("deny without enforcement fails closed to ENFORCE", func(t *testing.T) {
		r := deniedRun()
		client, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return jsonResp(200, map[string]any{
				"outcome": "DENY", "replayed": true,
				"run": r, "finalSubmission": finalSub(r.Id),
			}), nil
		})}))
		if err != nil {
			t.Fatal(err)
		}
		out, err := client.CheckAction(context.Background(), guardrail.CheckActionRequest{SceneKey: "deploy", BusinessID: "release"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !out.IsDenied() || out.EffectiveEnforcement() != openapi.ENFORCE || out.IsAuditDeny() || !out.ShouldBlock() {
			t.Fatalf("missing enforcement did not fail closed: %+v", out)
		}
	})

	t.Run("unknown enforcement or disabled with enforcement fails closed", func(t *testing.T) {
		r := deniedRun()
		for _, body := range []map[string]any{
			{"outcome": "DENY", "replayed": true, "enforcement": "SHADOW", "run": r, "finalSubmission": finalSub(r.Id)},
			{"outcome": "NOT_ENABLED", "replayed": false, "enforcement": "AUDIT"},
		} {
			client, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResp(200, body), nil
			})}))
			if err != nil {
				t.Fatal(err)
			}
			if out, err := client.CheckAction(context.Background(), guardrail.CheckActionRequest{SceneKey: "deploy", BusinessID: "release"}, nil); err == nil || out != nil {
				t.Fatalf("accepted invalid enforcement response: %+v %v", out, err)
			}
		}
	})

	t.Run("ListRuns passes enforcement query filter", func(t *testing.T) {
		client, err := guardrail.NewClient("https://guardrail.test", guardrail.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("enforcement") != "AUDIT" {
				t.Fatalf("missing enforcement query: %s", r.URL.RawQuery)
			}
			return jsonResp(200, map[string]any{"items": []any{}}), nil
		})}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.ListRuns(context.Background(), &guardrail.ListRunsFilter{Enforcement: string(openapi.AUDIT)}); err != nil {
			t.Fatal(err)
		}
	})
}
