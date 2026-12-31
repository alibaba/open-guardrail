package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	runapp "github.com/alibaba/open-guardrail/internal/application/run"
	"github.com/alibaba/open-guardrail/internal/application/spec"
	"github.com/alibaba/open-guardrail/internal/domain/resource"
	rundomain "github.com/alibaba/open-guardrail/internal/domain/run"
)

func TestSceneSoftDeleteHidesAssociatedRecords(t *testing.T) {
	for _, backend := range registeredDrivers() {
		t.Run(backend.name, func(t *testing.T) {
			store := identityStore(t, backend.name)
			ctx := context.Background()
			for _, query := range []string{"INSERT INTO workspace(workspace_id,name) VALUES('w','w')", "INSERT INTO project(project_id,workspace_id,name) VALUES('p',(SELECT id FROM workspace WHERE workspace_id='w'),'p')"} {
				if _, err := store.db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			scope := spec.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "admin"}
			specs := spec.New(store.Specs())
			initialized, _, err := specs.InitializeScene(ctx, scope, "recovery", "Recovery", "Default", sampleSpec, "init")
			if err != nil {
				t.Fatal(err)
			}
			extra, _, err := specs.CreatePolicy(ctx, scope, "recovery", "Extra", "extra")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := specs.SetResourceAdmins(ctx, scope, spec.Target{ResourceType: spec.ResourcePolicy, ResourceID: extra.ID}, []string{"editor"}); err != nil {
				t.Fatal(err)
			}
			other, _, err := specs.InitializeScene(ctx, scope, "release", "Release", "Default", sampleSpec, "other")
			if err != nil {
				t.Fatal(err)
			}
			if initialized.Scene.CreatedBy == nil || *initialized.Scene.CreatedBy != "admin" || initialized.Scene.CreatedAt == nil || initialized.Scene.UpdatedBy == nil || *initialized.Scene.UpdatedBy != "admin" || initialized.Scene.UpdatedAt == nil || *initialized.Scene.CreatedAt != *initialized.Scene.UpdatedAt {
				t.Fatalf("initial scene metadata: %+v", initialized.Scene)
			}
			if _, err := specs.SetResourceAdmins(ctx, scope, spec.Target{ResourceType: spec.ResourceScene, ResourceID: "p:recovery"}, []string{"admin", "editor"}); err != nil {
				t.Fatal(err)
			}
			editor := scope
			editor.ActorID = "editor"
			renamed, err := specs.RenameScene(ctx, editor, "recovery", "Renamed")
			if err != nil || renamed.UpdatedBy == nil || *renamed.UpdatedBy != "editor" || renamed.UpdatedAt == nil || renamed.CreatedBy == nil || *renamed.CreatedBy != "admin" {
				t.Fatalf("renamed scene metadata: %+v err=%v", renamed, err)
			}
			runs := store.Runs()
			runScope := runapp.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "admin", SubmissionCredentialHash: strings.Repeat("a", 64)}
			digest := strings.Repeat("a", 64)
			input := runapp.PolicyRunCreateInput{SceneKey: "recovery", ChangeSetJSON: "{}", ChangeSetDigest: digest, IdempotencyKey: "run-1", RequestDigest: digest, SubmissionTokenHash: digest, Now: 1000}
			run, _, _, err := runs.CreatePolicyRun(ctx, runScope, input)
			if err != nil {
				t.Fatal(err)
			}
			stranger := scope
			stranger.ActorID = "stranger"
			if err := specs.DeleteScene(ctx, stranger, "recovery"); !errors.Is(err, spec.ErrForbidden) {
				t.Fatalf("stranger deleted scene: %v", err)
			}
			if _, err := specs.GetSceneModel(ctx, scope, "recovery"); err != nil {
				t.Fatalf("unauthorized deletion changed scene: %v", err)
			}
			if ids, err := specs.ListAdminResources(ctx, "editor", spec.ResourcePolicy); err != nil || len(ids) != 1 || ids[0] != extra.ID {
				t.Fatalf("unauthorized deletion changed policy grants: %v %v", ids, err)
			}
			if err := specs.DeleteScene(ctx, scope, "recovery"); err != nil {
				t.Fatal(err)
			}
			if scenes, err := specs.ListSceneModels(ctx, scope); err != nil || len(scenes) != 1 || scenes[0].Key != "release" {
				t.Fatalf("scenes=%v err=%v", scenes, err)
			}
			if ids, err := specs.ListAdminResources(ctx, "editor", spec.ResourceScene); err != nil || len(ids) != 0 {
				t.Fatalf("deleted scene grants: %v %v", ids, err)
			}
			if ids, err := specs.ListAdminResources(ctx, "editor", spec.ResourcePolicy); err != nil || len(ids) != 0 {
				t.Fatalf("deleted child policy grants: %v %v", ids, err)
			}
			if ids, err := specs.ListAdminResources(ctx, "admin", spec.ResourcePolicy); err != nil || len(ids) != 1 || ids[0] != other.Policy.ID {
				t.Fatalf("unrelated policy grants: %v %v", ids, err)
			}
			if _, err := specs.GetSceneModel(ctx, scope, "recovery"); !errors.Is(err, spec.ErrNotFound) {
				t.Fatalf("scene detail: %v", err)
			}
			if policies, err := specs.ListPolicies(ctx, scope, "recovery"); err != nil || len(policies) != 0 {
				t.Fatalf("policies=%v err=%v", policies, err)
			}
			if _, err := specs.GetPolicy(ctx, scope, initialized.Policy.ID); !errors.Is(err, spec.ErrNotFound) {
				t.Fatalf("policy detail: %v", err)
			}
			if _, err := specs.GetPolicyRevision(ctx, scope, initialized.Revision.ID); !errors.Is(err, spec.ErrNotFound) {
				t.Fatalf("revision detail: %v", err)
			}
			if page, _, err := runs.ListPolicyRuns(ctx, runScope, runapp.RunFilter{}, 20, 0, "", 1000); err != nil || len(page) != 0 {
				t.Fatalf("runs=%v err=%v", page, err)
			}
			if total, err := runs.CountPolicyRuns(ctx, runScope, runapp.RunFilter{}, 1000); err != nil || total != 0 {
				t.Fatalf("run count=%d err=%v", total, err)
			}
			if _, err := runs.GetPolicyRun(ctx, runScope, run.ID); !errors.Is(err, runapp.ErrNotFound) {
				t.Fatalf("run detail: %v", err)
			}
			if _, err := runs.GetRunPolicyRevision(ctx, runScope, run.ID); err != nil {
				t.Fatalf("historical run revision: %v", err)
			}
			if _, err := runs.RefreshPolicyRun(ctx, runScope, run.ID, 1000); !errors.Is(err, runapp.ErrNotFound) {
				t.Fatalf("run refresh: %v", err)
			}
			if _, err := runs.RotatePolicySubmissionCredential(ctx, runScope, run.ID, digest, func() int64 { return 1000 }); !errors.Is(err, runapp.ErrNotFound) {
				t.Fatalf("run credential rotation: %v", err)
			}
			snapshot := rundomain.SubmissionSnapshot{BaseSubmissionNo: 0, FinishRun: true, Verdict: "PASS", Summary: "healthy", Checks: []rundomain.CheckSnapshot{{CheckID: "readiness", Verdict: "PASS", Summary: "healthy", Evidence: []rundomain.Observation{{RequirementID: "health", ObservedAt: "2026-10-26T00:00:00Z", QuerySummary: "health check", ResultSummary: "healthy"}}}}}
			if _, _, err := runs.SubmitSnapshot(ctx, runScope, run.ID, runapp.SnapshotSubmitInput{IdempotencyKey: "submit", Snapshot: snapshot, Now: func() int64 { return 1000 }}); !errors.Is(err, runapp.ErrNotFound) {
				t.Fatalf("new run submission: %v", err)
			}
			if err := specs.DeleteBinding(ctx, scope, "recovery", resource.Reference{Kind: "app", ID: "1"}); !errors.Is(err, spec.ErrNotFound) {
				t.Fatalf("binding deletion: %v", err)
			}
			if _, _, err := specs.InitializeScene(ctx, scope, "recovery", "Recovery", "Default", sampleSpec, "reinit"); !errors.Is(err, spec.ErrNotFound) {
				t.Fatalf("scene key reused: %v", err)
			}
			input.IdempotencyKey = "run-2"
			if _, _, _, err := runs.CreatePolicyRun(ctx, runScope, input); !errors.Is(err, runapp.ErrNotFound) {
				t.Fatalf("new run: %v", err)
			}
			if err := specs.DeleteScene(ctx, scope, "recovery"); !errors.Is(err, spec.ErrNotFound) {
				t.Fatalf("repeat delete: %v", err)
			}
			var count int
			if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM guardrail_run WHERE run_id=$1", run.ID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("retained run=%d err=%v", count, err)
			}
		})
	}
}
