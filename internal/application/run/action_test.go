package run

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/alibaba/open-guardrail/extension/resource"
)

func TestActionObservesCurrentStateBeforeReuse(t *testing.T) {
	ctx := context.Background()
	scope := Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "operator"}
	input := CheckActionInput{SceneKey: "release", BusinessID: "deploy-1", Resources: []resource.Reference{{Kind: "app", ID: "a"}}}
	repo := &createRepository{err: ErrActionNotEnabled}
	calls := 0
	service := New(repo).WithScenePlugins(fixedScenePlugins(enricherFunc(func(_ context.Context, r resource.ChangeSetRequest) (json.RawMessage, error) {
		calls++
		if r.BusinessID != input.BusinessID || len(r.Resources) != 1 || r.Resources[0] != input.Resources[0] {
			t.Fatal("missing operation context")
		}
		if calls == 3 {
			return nil, errors.New("offline")
		}
		if calls == 2 {
			return json.RawMessage(`{"batch":2}`), nil
		}
		return json.RawMessage(`{"batch":1}`), nil
	}), resolverFunc(func(_ context.Context, r resource.ResolveRequest) (resource.Resolution, error) {
		return resource.Resolution{Groups: [][]resource.Reference{{{Kind: "app", ID: "resolved"}}}}, nil
	})))
	var previous string
	for range 2 {
		result, err := service.CheckAction(ctx, scope, input)
		if err != nil || result.Outcome != "NOT_ENABLED" || result.Run != nil || !repo.input.ActionCheck || repo.input.ChangeSetDigest == previous || repo.input.ResourceGroups[0][0].ID != "resolved" {
			t.Fatalf("stale check: %+v %v", result, err)
		}
		previous = repo.input.ChangeSetDigest
	}
	if _, err := service.CheckAction(ctx, scope, input); !errors.Is(err, resource.ErrUnavailable) {
		t.Fatalf("SPI failure: %v", err)
	}
}

func TestActionCheckRejectsSubmissionScope(t *testing.T) {
	svc := New(nil).WithScenePlugins(func(context.Context, Scope, string) (ScenePlugins, error) {
		t.Fatal("submission scope must be rejected before reading Scene configuration")
		return ScenePlugins{}, nil
	})
	scope := Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "run-token:run-1", SubmissionCredentialHash: "credential-hash"}
	input := CheckActionInput{SceneKey: "deploy", Resources: []resource.Reference{{Kind: "app", ID: "7"}}, BusinessID: "release", ChangeSet: json.RawMessage(`{}`)}
	if _, err := svc.CheckAction(context.Background(), scope, input); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("submission scope must be unauthorized, got %v", err)
	}
}

type deniedActionRepository struct{ Repository }

func (deniedActionRepository) GetRunSubmission(_ context.Context, _ Scope, runID, id string) (StoredSubmission, error) {
	return StoredSubmission{SnapshotSubmission: SnapshotSubmission{RunID: runID, ID: id, Verdict: "BLOCKED", FinishRun: true}}, nil
}

func TestActionDenialIncludesFinalSubmission(t *testing.T) {
	svc := New(deniedActionRepository{})
	expires := svc.nowUnix() + 60
	result, decision, id := "BLOCKED", "DENY", "sub-1"
	current := PolicyRun{ID: "run-1", Status: "FINISHED", Result: &result, Decision: &decision, DecisionExpiresAt: &expires, FinalSubmissionID: &id}
	out, err := svc.actionResult(context.Background(), Scope{}, createResult{run: current, enforcement: "AUDIT"})
	if err != nil || out.Outcome != "DENY" || out.Enforcement != "AUDIT" || out.FinalSubmission == nil || out.FinalSubmission.ID != id || out.SubmissionCredential != nil {
		t.Fatalf("denial: %+v %v", out, err)
	}
}

type resolveRepository struct {
	Repository
	input  PolicySelectionResolveInput
	result ResolvePolicyResult
	err    error
}

func (r *resolveRepository) ResolvePolicySelection(_ context.Context, _ Scope, in PolicySelectionResolveInput) (ResolvePolicyResult, error) {
	r.input = in
	return r.result, r.err
}

func TestResolvePolicyUsesSPIAndRejectsSubmissionScope(t *testing.T) {
	ctx := context.Background()
	subScope := Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "run-token:run-1", SubmissionCredentialHash: "credential-hash"}
	guardSvc := New(nil).WithScenePlugins(func(context.Context, Scope, string) (ScenePlugins, error) {
		t.Fatal("submission scope must be rejected before reading Scene configuration")
		return ScenePlugins{}, nil
	})
	if _, err := guardSvc.ResolvePolicy(ctx, subScope, ResolvePolicyInput{SceneKey: "deploy"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("submission scope must be unauthorized, got %v", err)
	}

	scope := Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "operator"}
	repo := &resolveRepository{err: ErrActionNotEnabled}
	calls := 0
	service := New(repo).WithScenePlugins(fixedScenePlugins(enricherFunc(func(_ context.Context, r resource.ChangeSetRequest) (json.RawMessage, error) {
		if !r.ReadOnly {
			t.Fatalf("ResolvePolicy must mark ChangeSetRequest.ReadOnly=true")
		}
		calls++
		if calls == 2 {
			return nil, errors.New("offline")
		}
		return json.RawMessage(`{"flowInstId":"42","commonContext":{"sourceType":"FLOW_INSTANCE"}}`), nil
	}), resolverFunc(func(_ context.Context, r resource.ResolveRequest) (resource.Resolution, error) {
		return resource.Resolution{Groups: [][]resource.Reference{
			{{Kind: "repository", ID: "79454"}},
			{{Kind: "application", ID: "358777"}},
		}}, nil
	})))

	if _, err := service.ResolvePolicy(ctx, scope, ResolvePolicyInput{SceneKey: ""}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty sceneKey: %v", err)
	}
	if _, err := service.ResolvePolicy(ctx, scope, ResolvePolicyInput{SceneKey: "release", ChangeSet: json.RawMessage(`{invalid`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid changeSet: %v", err)
	}

	disabled, err := service.ResolvePolicy(ctx, scope, ResolvePolicyInput{
		SceneKey:  "release",
		ChangeSet: json.RawMessage(`{"flowInstId":"42"}`),
	})
	if err != nil || disabled.Enabled || len(repo.input.ResourceGroups) != 2 || repo.input.ResourceGroups[0][0].Kind != "repository" || repo.input.ResourceGroups[1][0].ID != "358777" {
		t.Fatalf("disabled resolve: %+v %+v %v", disabled, repo.input, err)
	}

	if _, err := service.ResolvePolicy(ctx, scope, ResolvePolicyInput{
		SceneKey:  "release",
		ChangeSet: json.RawMessage(`{"flowInstId":"42"}`),
	}); !errors.Is(err, resource.ErrUnavailable) {
		t.Fatalf("SPI failure must fail closed: %v", err)
	}
}
