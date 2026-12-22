package guardrail_test

import (
	"encoding/json"
	"testing"
	"time"

	guardrail "github.com/alibaba/open-guardrail/sdks/go"
	"github.com/alibaba/open-guardrail/sdks/go/openapi"
)

func TestBuildAgentPayloadNeedEvidenceFresh(t *testing.T) {
	client, err := guardrail.NewClient("https://guardrail.example/", guardrail.WithWorkspace("workspace-1"), guardrail.WithProject("project-1"))
	if err != nil {
		t.Fatal(err)
	}
	bid := "deploy-9527"
	subPath := "/runtime/v1alpha1/workspaces/workspace-1/runs/run_123/submissions"
	res := &guardrail.ActionCheckResult{
		ActionCheckResponse: openapi.ActionCheckResponse{
			Outcome:  openapi.ActionCheckNeedEvidence,
			Replayed: false,
			Run: &openapi.PolicyRun{
				Id:                 "run_123",
				SceneKey:           "deploy-resume",
				BusinessId:         &bid,
				Status:             openapi.PolicyRunStatusOPEN,
				DeadlineAt:         1797910000,
				LatestSubmissionNo: 0,
				ChangeSet:          json.RawMessage(`{"batch":1,"targetVersion":"20261222.1"}`),
			},
			PolicyRevision: &openapi.PolicyRevision{
				Id:       "rev_1",
				PolicyId: "pol_1",
				Yaml:     "apiVersion: guardrail.open/v1alpha1\n",
			},
			SubmissionUrl: &subPath,
			SubmissionCredential: &openapi.RunSubmissionCredential{
				RunId:     "run_123",
				Token:     "ogrt_test_token",
				ExpiresAt: 1797910000,
			},
		},
	}

	payload, err := client.BuildAgentPayload(res)
	if err != nil {
		t.Fatalf("BuildAgentPayload failed: %v", err)
	}
	if payload.GuardrailRunID != "run_123" || payload.Lifecycle != openapi.PolicyRunStatusOPEN {
		t.Fatalf("unexpected run metadata: %+v", payload)
	}
	if payload.Submission == nil {
		t.Fatalf("expected submission target")
	}
	wantURL := "https://guardrail.example/runtime/v1alpha1/workspaces/workspace-1/runs/run_123/submissions?projectId=project-1"
	if payload.Submission.URL != wantURL {
		t.Fatalf("got URL %q, want %q", payload.Submission.URL, wantURL)
	}
	if payload.Submission.BearerToken != "ogrt_test_token" || payload.Submission.ExpiresAt != 1797910000 || payload.Submission.BaseSubmissionNo != 0 {
		t.Fatalf("unexpected submission target: %+v", payload.Submission)
	}
	if payload.Result != nil {
		t.Fatalf("expected nil Result for OPEN run, got %+v", payload.Result)
	}

	// Verify it drops cleanly into a caller's own business envelope as JSON.
	envelope := map[string]any{
		"code":             "NEED_GUARDRAIL",
		"orderId":          "SQL-8821",
		"guardrailPayload": payload,
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	gp, ok := decoded["guardrailPayload"].(map[string]any)
	if !ok || gp["guardrailRunId"] != "run_123" || gp["policyYaml"] != "apiVersion: guardrail.open/v1alpha1\n" {
		t.Fatalf("unexpected serialized guardrailPayload: %s", raw)
	}
}

func TestBuildAgentPayloadPreservesExistingProjectIDAndSupportsTokenOverride(t *testing.T) {
	client, err := guardrail.NewClient("https://guardrail.example", guardrail.WithProject("proj-1"))
	if err != nil {
		t.Fatal(err)
	}
	subPath := "/runtime/v1alpha1/workspaces/ws/runs/run_2/submissions?projectId=proj-1"
	res := &guardrail.ActionCheckResult{
		ActionCheckResponse: openapi.ActionCheckResponse{
			Outcome:  openapi.ActionCheckNeedEvidence,
			Replayed: true,
			Run: &openapi.PolicyRun{
				Id:                 "run_2",
				SceneKey:           "deploy",
				Status:             openapi.PolicyRunStatusOPEN,
				DeadlineAt:         1797915000,
				LatestSubmissionNo: 1,
			},
			SubmissionUrl: &subPath,
		},
	}

	// Without override: replayed run omits bearerToken.
	p1, err := client.BuildAgentPayload(res)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Submission.URL != "https://guardrail.example/runtime/v1alpha1/workspaces/ws/runs/run_2/submissions?projectId=proj-1" {
		t.Fatalf("unexpected URL: %q", p1.Submission.URL)
	}
	if p1.Submission.BearerToken != "" || p1.Submission.BaseSubmissionNo != 1 {
		t.Fatalf("unexpected replay submission: %+v", p1.Submission)
	}

	// With rotated/cached token override within deadline.
	p2, err := client.BuildAgentPayload(res, guardrail.WithSubmissionToken("ogrt_rotated", 1797912345))
	if err != nil {
		t.Fatal(err)
	}
	if p2.Submission.BearerToken != "ogrt_rotated" || p2.Submission.ExpiresAt != 1797912345 {
		t.Fatalf("unexpected override submission: %+v", p2.Submission)
	}

	// Reject empty override token, non-positive expiry, or expiry past run deadline.
	if _, err := client.BuildAgentPayload(res, guardrail.WithSubmissionToken("", 1797912345)); err == nil {
		t.Fatal("expected error for empty override token")
	}
	if _, err := client.BuildAgentPayload(res, guardrail.WithSubmissionToken("ogrt_rotated", 0)); err == nil {
		t.Fatal("expected error for zero override expiry")
	}
	if _, err := client.BuildAgentPayload(res, guardrail.WithSubmissionToken("ogrt_rotated", 1797915001)); err == nil {
		t.Fatal("expected error for override expiry past run deadline")
	}
}

func TestBuildAgentPayloadTerminalOutcomesOmitSubmission(t *testing.T) {
	client, err := guardrail.NewClient("https://guardrail.example")
	if err != nil {
		t.Fatal(err)
	}
	denyDecision := openapi.DENY
	blockedVerdict := openapi.BLOCKED
	auditMode := openapi.AUDIT
	exp := time.Now().Add(time.Minute).Unix()
	denyRes := &guardrail.ActionCheckResult{
		ActionCheckResponse: openapi.ActionCheckResponse{
			Outcome:     openapi.ActionCheckDeny,
			Enforcement: &auditMode,
			Run: &openapi.PolicyRun{
				Id:                "run_deny",
				SceneKey:          "deploy",
				Status:            openapi.PolicyRunStatusFINISHED,
				Decision:          &denyDecision,
				Result:            &blockedVerdict,
				DecisionExpiresAt: &exp,
			},
			FinalSubmission: &openapi.StoredSubmission{
				Id:      "sub_1",
				RunId:   "run_deny",
				Verdict: openapi.BLOCKED,
				Summary: "error rate exceeded threshold",
				Snapshot: openapi.SnapshotSubmitRequest{
					Checks: []openapi.SnapshotCheck{
						{CheckId: "error-rate", Verdict: openapi.BLOCKED, Summary: "5xx > 1%"},
					},
				},
			},
		},
	}

	payload, err := client.BuildAgentPayload(denyRes)
	if err != nil {
		t.Fatal(err)
	}
	if payload.Submission != nil {
		t.Fatalf("terminal DENY must not include submission target: %+v", payload.Submission)
	}
	if payload.Result == nil || payload.Result.Outcome != openapi.ActionCheckDeny ||
		payload.Result.Verdict != openapi.BLOCKED || payload.Result.Decision != openapi.DENY ||
		payload.Result.Enforcement != openapi.AUDIT || payload.Result.Summary != "error rate exceeded threshold" ||
		len(payload.Result.Checks) != 1 {
		t.Fatalf("unexpected DENY result: %+v", payload.Result)
	}

	// ALLOW + FinalSubmission(PASS)
	allowDecision := openapi.ALLOW
	passVerdict := openapi.PASS
	allowRes := &guardrail.ActionCheckResult{
		ActionCheckResponse: openapi.ActionCheckResponse{
			Outcome: openapi.ActionCheckAllow,
			Run: &openapi.PolicyRun{
				Id:                "run_allow",
				SceneKey:          "deploy",
				Status:            openapi.PolicyRunStatusFINISHED,
				Decision:          &allowDecision,
				Result:            &passVerdict,
				DecisionExpiresAt: &exp,
			},
			FinalSubmission: &openapi.StoredSubmission{
				Id:      "sub_2",
				RunId:   "run_allow",
				Verdict: openapi.PASS,
				Summary: "all checks healthy",
				Snapshot: openapi.SnapshotSubmitRequest{
					Checks: []openapi.SnapshotCheck{
						{CheckId: "error-rate", Verdict: openapi.PASS, Summary: "0.01%"},
					},
				},
			},
		},
	}
	allowPayload, err := client.BuildAgentPayload(allowRes)
	if err != nil {
		t.Fatal(err)
	}
	if allowPayload.Submission != nil {
		t.Fatalf("terminal ALLOW must not include submission target: %+v", allowPayload.Submission)
	}
	if allowPayload.Result == nil || allowPayload.Result.Outcome != openapi.ActionCheckAllow ||
		allowPayload.Result.Verdict != openapi.PASS || allowPayload.Result.Decision != openapi.ALLOW ||
		allowPayload.Result.Enforcement != openapi.ENFORCE || allowPayload.Result.Summary != "all checks healthy" ||
		allowPayload.Result.ExpiresAt != exp || len(allowPayload.Result.Checks) != 1 {
		t.Fatalf("unexpected ALLOW result: %+v", allowPayload.Result)
	}
}

func TestBuildAgentPayloadRejectsInvalidInputsAndUnsafeURLs(t *testing.T) {
	client, err := guardrail.NewClient("https://guardrail.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.BuildAgentPayload(nil); err == nil {
		t.Fatal("expected error for nil result")
	}
	if _, err := client.BuildAgentPayload(&guardrail.ActionCheckResult{
		ActionCheckResponse: openapi.ActionCheckResponse{Outcome: openapi.ActionCheckNotEnabled},
	}); err == nil {
		t.Fatal("expected error for NOT_ENABLED")
	}
	for _, unknownOutcome := range []openapi.ActionCheckOutcome{"", "UNKNOWN_FUTURE"} {
		if _, err := client.BuildAgentPayload(&guardrail.ActionCheckResult{
			ActionCheckResponse: openapi.ActionCheckResponse{
				Outcome: unknownOutcome,
				Run:     &openapi.PolicyRun{Id: "run_x", Status: openapi.PolicyRunStatusFINISHED},
			},
		}); err == nil {
			t.Fatalf("expected error for unknown outcome %q", unknownOutcome)
		}
	}

	for _, badURL := range []string{
		"",
		"https://evil.example/submissions",
		"//evil.example/submissions",
		"runtime/v1alpha1/submissions",
		"/runtime/v1alpha1/submissions#frag",
		"/runtime/v1alpha1/../admin/submissions",
		"/runtime/./v1alpha1/submissions",
		`/runtime\v1alpha1/submissions`,
	} {
		u := badURL
		res := &guardrail.ActionCheckResult{
			ActionCheckResponse: openapi.ActionCheckResponse{
				Outcome:       openapi.ActionCheckNeedEvidence,
				Run:           &openapi.PolicyRun{Id: "run_bad", Status: openapi.PolicyRunStatusOPEN},
				SubmissionUrl: &u,
			},
		}
		if _, err := client.BuildAgentPayload(res); err == nil {
			t.Fatalf("expected error for unsafe submissionUrl %q", badURL)
		}
	}
}
