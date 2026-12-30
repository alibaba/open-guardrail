package storage

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/alibaba/open-guardrail/extension/resource"
	runapp "github.com/alibaba/open-guardrail/internal/application/run"
	"github.com/alibaba/open-guardrail/internal/application/spec"
	rundomain "github.com/alibaba/open-guardrail/internal/domain/run"
)

func TestBindingAndRunEnforcementLifecycle(t *testing.T) {
	for _, backend := range registeredDrivers() {
		t.Run(backend.name, func(t *testing.T) {
			store := identityStore(t, backend.name)
			ctx := context.Background()
			for _, query := range []string{
				"INSERT INTO workspace(workspace_id,name) VALUES('w','w')",
				"INSERT INTO project(project_id,workspace_id,name) VALUES('p',(SELECT id FROM workspace WHERE workspace_id='w'),'p')",
			} {
				if _, err := store.db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			specScope := spec.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "admin", Unrestricted: true}
			runScope := runapp.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "operator"}
			specs := spec.New(store.Specs())
			runs := runapp.New(store.Runs()).WithScenePlugins(func(context.Context, runapp.Scope, string) (runapp.ScenePlugins, error) {
				return runapp.ScenePlugins{}, nil
			})

			initialized, _, err := specs.InitializeSceneWithOptions(ctx, specScope, "recovery", "Recovery", "Standard", sampleSpec, "init", spec.InitializationOptions{SetAsDefault: false})
			if err != nil {
				t.Fatal(err)
			}
			// Without a default policy, initialization leaves the column to the database.
			var storedMode string
			if err := store.db.QueryRowContext(ctx, "SELECT default_enforcement FROM scene WHERE scene_key='recovery'").Scan(&storedMode); err != nil || storedMode != spec.EnforcementAudit {
				t.Fatalf("database default: %q %v", storedMode, err)
			}
			appAudit := resource.Reference{Kind: "application", ID: "101"}
			appEnforce := resource.Reference{Kind: "application", ID: "102"}
			appDisabled := resource.Reference{Kind: "application", ID: "103"}

			// A new default observes, while an explicit binding wins.
			scene, err := specs.SetDefaultPolicy(ctx, specScope, "recovery", &initialized.Policy.ID, nil)
			if err != nil || scene.DefaultEnforcement != spec.EnforcementAudit {
				t.Fatalf("scene default: %+v %v", scene, err)
			}
			if _, err = specs.SetDefaultPolicy(ctx, specScope, "recovery", nil, &initialized.Policy.ID); err != nil {
				t.Fatal(err)
			}
			bEnforce, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appEnforce, PolicyID: initialized.Policy.ID, Enforcement: spec.EnforcementEnforce})
			if err != nil || bEnforce.Enforcement != spec.EnforcementEnforce {
				t.Fatalf("default enforcement: %+v %v", bEnforce, err)
			}
			preserved, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appEnforce, PolicyID: initialized.Policy.ID})
			if err != nil || preserved.Enforcement != spec.EnforcementEnforce {
				t.Fatalf("update changed existing enforcement: %+v %v", preserved, err)
			}
			// New bindings default to AUDIT.
			bAudit, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appAudit, PolicyID: initialized.Policy.ID})
			if err != nil || bAudit.Enforcement != spec.EnforcementAudit {
				t.Fatalf("audit binding: %+v %v", bAudit, err)
			}
			// Invalid enforcement rejected.
			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appAudit, PolicyID: initialized.Policy.ID, Enforcement: "SHADOW"}); !errors.Is(err, spec.ErrInvalid) {
				t.Fatalf("invalid enforcement accepted: %v", err)
			}

			// ListBindings returns persisted enforcement values.
			page, err := specs.ListBindings(ctx, specScope, "recovery", 10, nil)
			if err != nil || len(page.Items) != 2 || page.Items[0].Enforcement != spec.EnforcementAudit || page.Items[1].Enforcement != spec.EnforcementEnforce {
				t.Fatalf("list bindings: %+v %v", page, err)
			}

			// Multi-resource group with conflicting enforcement fails closed.
			_, err = runs.CheckAction(ctx, runScope, runapp.CheckActionInput{
				SceneKey: "recovery", BusinessID: "rel-conflict",
				Resources: []resource.Reference{appAudit, appEnforce},
				ChangeSet: json.RawMessage(`{"batch":1}`),
			})
			if !errors.Is(err, runapp.ErrBindingConflict) {
				t.Fatalf("conflicting enforcement in group: got %v, want ErrBindingConflict", err)
			}

			// Unbound resource with no Scene default policy stays NOT_ENABLED without enforcement.
			disabled, err := runs.CheckAction(ctx, runScope, runapp.CheckActionInput{
				SceneKey: "recovery", BusinessID: "rel-disabled",
				Resources: []resource.Reference{appDisabled},
				ChangeSet: json.RawMessage(`{"batch":1}`),
			})
			if err != nil || disabled.Outcome != "NOT_ENABLED" || disabled.Enforcement != "" || disabled.Run != nil {
				t.Fatalf("disabled check: %+v %v", disabled, err)
			}

			// AUDIT resource: NEED_EVIDENCE -> submit BLOCKED -> DENY + AUDIT.
			auditInput := runapp.CheckActionInput{
				SceneKey: "recovery", BusinessID: "rel-audit",
				Resources:  []resource.Reference{appAudit},
				References: []resource.RunReference{{Kind: "application", ID: "101"}},
				ChangeSet:  json.RawMessage(`{"batch":1}`),
			}
			first, err := runs.CheckAction(ctx, runScope, auditInput)
			if err != nil || first.Outcome != "NEED_EVIDENCE" || first.Replayed || first.Enforcement != spec.EnforcementAudit || first.Run == nil || first.Run.Enforcement != spec.EnforcementAudit || first.SubmissionCredential == nil {
				t.Fatalf("audit need evidence: %+v %v", first, err)
			}

			// Submit a BLOCKED snapshot to finish the Run honestly as BLOCKED/DENY.
			subScope, err := runs.Authenticate(ctx, first.Run.ID, first.SubmissionCredential.Token)
			if err != nil {
				t.Fatal(err)
			}
			blockedSnap := rundomain.SubmissionSnapshot{
				BaseSubmissionNo: 0, FinishRun: true, Verdict: "BLOCKED", Summary: "risky change",
				Checks: []rundomain.CheckSnapshot{{
					CheckID: "readiness", Verdict: "BLOCKED", Summary: "failed check",
					Evidence: []rundomain.Observation{{
						RequirementID: "health", ObservedAt: "2026-12-19T00:00:00Z",
						QuerySummary: "check health", ResultSummary: "unhealthy",
					}},
				}},
			}
			if _, _, err := runs.Submit(ctx, subScope, first.Run.ID, "sub-1", blockedSnap); err != nil {
				t.Fatal(err)
			}

			// CheckAction under AUDIT returns honest DENY + enforcement=AUDIT.
			auditDeny, err := runs.CheckAction(ctx, runScope, auditInput)
			if err != nil || auditDeny.Outcome != "DENY" || !auditDeny.Replayed || auditDeny.Enforcement != spec.EnforcementAudit || auditDeny.Run == nil || auditDeny.Run.ID != first.Run.ID || auditDeny.Run.Enforcement != spec.EnforcementAudit || auditDeny.Run.Decision == nil || *auditDeny.Run.Decision != "DENY" || auditDeny.FinalSubmission == nil {
				t.Fatalf("audit deny: %+v %v", auditDeny, err)
			}

			// Switch the same binding from AUDIT to ENFORCE without changing policyId.
			switched, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appAudit, PolicyID: initialized.Policy.ID, Enforcement: spec.EnforcementEnforce})
			if err != nil || switched.Enforcement != spec.EnforcementEnforce {
				t.Fatalf("switch to enforce: %+v %v", switched, err)
			}

			// Re-checking the same batch reuses the existing DENY Run, returns live enforcement=ENFORCE,
			// while preserving Run.Enforcement=AUDIT as its historical snapshot.
			nowEnforced, err := runs.CheckAction(ctx, runScope, auditInput)
			if err != nil || nowEnforced.Outcome != "DENY" || !nowEnforced.Replayed || nowEnforced.Run == nil || nowEnforced.Run.ID != first.Run.ID || nowEnforced.Enforcement != spec.EnforcementEnforce || nowEnforced.Run.Enforcement != spec.EnforcementAudit {
				t.Fatalf("post-switch enforce check: %+v %v", nowEnforced, err)
			}

			// Create an ENFORCE Run for filtering verification.
			enforceInput := runapp.CheckActionInput{
				SceneKey: "recovery", BusinessID: "rel-enforce",
				Resources:  []resource.Reference{appEnforce},
				References: []resource.RunReference{{Kind: "application", ID: "102"}},
				ChangeSet:  json.RawMessage(`{"batch":1}`),
			}
			enforcedCheck, err := runs.CheckAction(ctx, runScope, enforceInput)
			if err != nil || enforcedCheck.Outcome != "NEED_EVIDENCE" || enforcedCheck.Enforcement != spec.EnforcementEnforce || enforcedCheck.Run == nil || enforcedCheck.Run.Enforcement != spec.EnforcementEnforce {
				t.Fatalf("enforce check: %+v %v", enforcedCheck, err)
			}

			// List & Count filter by enforcement (both direct and with reference filter).
			auditFilter := runapp.RunFilter{SceneKey: "recovery", Enforcement: spec.EnforcementAudit}
			auditList, _, err := runs.List(ctx, runScope, auditFilter, 20, 0, "")
			if err != nil || len(auditList) != 1 || auditList[0].ID != first.Run.ID || auditList[0].Enforcement != spec.EnforcementAudit {
				t.Fatalf("audit list: %+v %v", auditList, err)
			}
			auditTotal, err := runs.Count(ctx, runScope, auditFilter)
			if err != nil || auditTotal != 1 {
				t.Fatalf("audit count=%d err=%v", auditTotal, err)
			}
			enforceFilter := runapp.RunFilter{SceneKey: "recovery", Enforcement: spec.EnforcementEnforce, ReferenceKind: "application", ReferenceID: "102"}
			enforceList, _, err := runs.List(ctx, runScope, enforceFilter, 20, 0, "")
			if err != nil || len(enforceList) != 1 || enforceList[0].ID != enforcedCheck.Run.ID || enforceList[0].Enforcement != spec.EnforcementEnforce {
				t.Fatalf("enforce ref list: %+v %v", enforceList, err)
			}
			enforceRefTotal, err := runs.Count(ctx, runScope, enforceFilter)
			if err != nil || enforceRefTotal != 1 {
				t.Fatalf("enforce ref count=%d err=%v", enforceRefTotal, err)
			}
			auditRefTotal, err := runs.Count(ctx, runScope, runapp.RunFilter{SceneKey: "recovery", Enforcement: spec.EnforcementAudit, ReferenceKind: "application", ReferenceID: "102"})
			if err != nil || auditRefTotal != 0 {
				t.Fatalf("audit ref mismatch count=%d err=%v", auditRefTotal, err)
			}
			if _, err = specs.SetDefaultPolicy(ctx, specScope, "recovery", &initialized.Policy.ID, nil); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				ref  resource.Reference
				want string
			}{{appDisabled, spec.EnforcementAudit}, {appEnforce, spec.EnforcementEnforce}} {
				check, err := runs.CheckAction(ctx, runScope, runapp.CheckActionInput{
					SceneKey: "recovery", BusinessID: "priority-" + tc.ref.ID,
					Resources: []resource.Reference{tc.ref},
					ChangeSet: json.RawMessage(`{"batch":2}`),
				})
				if err != nil || check.Outcome != "NEED_EVIDENCE" || check.Enforcement != tc.want || check.Run == nil || check.Run.Enforcement != tc.want {
					t.Fatalf("scene fallback or binding override %v: %+v %v", tc, check, err)
				}
			}
		})
	}
}

func TestResolvePolicySelectionReadOnly(t *testing.T) {
	for _, backend := range registeredDrivers() {
		t.Run(backend.name, func(t *testing.T) {
			store := identityStore(t, backend.name)
			ctx := context.Background()
			for _, query := range []string{
				"INSERT INTO workspace(workspace_id,name) VALUES('w','w')",
				"INSERT INTO project(project_id,workspace_id,name) VALUES('p',(SELECT id FROM workspace WHERE workspace_id='w'),'p')",
			} {
				if _, err := store.db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			specScope := spec.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "admin", Unrestricted: true}
			runScope := runapp.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "operator"}
			specs := spec.New(store.Specs())
			runs := runapp.New(store.Runs()).WithScenePlugins(func(context.Context, runapp.Scope, string) (runapp.ScenePlugins, error) {
				return runapp.ScenePlugins{}, nil
			})

			init, _, err := specs.InitializeSceneWithOptions(ctx, specScope, "recovery", "Recovery", "Standard", sampleSpec, "init", spec.InitializationOptions{SetAsDefault: false})
			if err != nil {
				t.Fatal(err)
			}
			repoPolicy, _, err := specs.CreatePolicy(ctx, specScope, "recovery", "RepoPolicy", "repo-pol")
			if err != nil {
				t.Fatal(err)
			}
			repoRev, _, err := specs.PublishPolicyRevision(ctx, specScope, repoPolicy.ID, sampleSpec, "repo-rev-1", false)
			if err != nil {
				t.Fatal(err)
			}

			appAudit := resource.Reference{Kind: "application", ID: "101"}
			appEnforce := resource.Reference{Kind: "application", ID: "102"}
			appUnbound := resource.Reference{Kind: "application", ID: "103"}
			repoRef := resource.Reference{Kind: "repository", ID: "79454"}

			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appAudit, PolicyID: init.Policy.ID, Enforcement: spec.EnforcementAudit}); err != nil {
				t.Fatal(err)
			}
			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appEnforce, PolicyID: init.Policy.ID, Enforcement: spec.EnforcementEnforce}); err != nil {
				t.Fatal(err)
			}
			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: repoRef, PolicyID: repoPolicy.ID, PolicyRevisionID: &repoRev.ID, Enforcement: spec.EnforcementEnforce}); err != nil {
				t.Fatal(err)
			}

			// 1. Unbound resource without Scene default -> enabled=false.
			res, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appUnbound},
			})
			if err != nil || res.Enabled || res.Enforcement != "" || res.PolicyID != "" || res.Selection != nil {
				t.Fatalf("unbound without default: %+v %v", res, err)
			}

			// 2. Application binding returns live enforcement and active revision.
			res, err = runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appAudit},
			})
			if err != nil || !res.Enabled || res.Enforcement != spec.EnforcementAudit || res.PolicyID != init.Policy.ID || res.PolicyRevisionID != init.Revision.ID || res.Selection == nil || res.Selection.Source != "binding" || res.Selection.RevisionMode != "active" {
				t.Fatalf("app audit binding: %+v %v", res, err)
			}

			// 3. Switching enforcement takes effect immediately on read-only resolve.
			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appAudit, PolicyID: init.Policy.ID, Enforcement: spec.EnforcementEnforce}); err != nil {
				t.Fatal(err)
			}
			res, err = runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appAudit},
			})
			if err != nil || !res.Enabled || res.Enforcement != spec.EnforcementEnforce {
				t.Fatalf("live enforcement switch: %+v %v", res, err)
			}

			// 4. Repository group takes precedence over application group and preserves pinned revision.
			res, err = store.Runs().ResolvePolicySelection(ctx, runScope, runapp.PolicySelectionResolveInput{
				SceneKey: "recovery",
				ResourceGroups: [][]resource.Reference{
					{repoRef},
					{appAudit},
				},
			})
			if err != nil || !res.Enabled || res.PolicyID != repoPolicy.ID || res.PolicyRevisionID != repoRev.ID || res.Enforcement != spec.EnforcementEnforce || res.Selection == nil || res.Selection.RevisionMode != "pinned" || len(res.Selection.Resources) != 1 || res.Selection.Resources[0] != repoRef {
				t.Fatalf("repo precedence: %+v %v", res, err)
			}

			// 5. Fallback to Scene default policy when set.
			if _, err := specs.SetDefaultPolicy(ctx, specScope, "recovery", &init.Policy.ID, nil, spec.EnforcementAudit); err != nil {
				t.Fatal(err)
			}
			res, err = runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appUnbound},
			})
			if err != nil || !res.Enabled || res.Enforcement != spec.EnforcementAudit || res.PolicyID != init.Policy.ID || res.PolicyRevisionID != init.Revision.ID || res.Selection != nil {
				t.Fatalf("scene default fallback: %+v %v", res, err)
			}

			// 6. Conflicting bindings in one group fail closed with ErrBindingConflict.
			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appAudit, PolicyID: init.Policy.ID, Enforcement: spec.EnforcementAudit}); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appAudit, appEnforce},
			}); !errors.Is(err, runapp.ErrBindingConflict) {
				t.Fatalf("conflicting enforcement must fail closed: got %v", err)
			}

			// 7. Missing Scene returns ErrSceneNotFound.
			if _, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "missing-scene", Resources: []resource.Reference{appAudit},
			}); !errors.Is(err, runapp.ErrSceneNotFound) {
				t.Fatalf("missing scene: got %v", err)
			}

			// 8. Bound policy (active / pinned draft) and archived Scene default fail closed with ErrSpecNotPublished.
			unpublishedPolicy, _, err := specs.CreatePolicy(ctx, specScope, "recovery", "UnpublishedPolicy", "unpub-pol")
			if err != nil {
				t.Fatal(err)
			}
			appUnpublished := resource.Reference{Kind: "application", ID: "104"}
			if _, err := specs.PutBinding(ctx, specScope, "recovery", spec.Binding{Resource: appUnpublished, PolicyID: unpublishedPolicy.ID, Enforcement: spec.EnforcementAudit}); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appUnpublished},
			}); !errors.Is(err, runapp.ErrSpecNotPublished) {
				t.Fatalf("unpublished bound policy must fail closed: got %v", err)
			}

			draftRev, err := specs.SavePolicyDraft(ctx, specScope, unpublishedPolicy.ID, sampleSpec)
			if err != nil {
				t.Fatal(err)
			}
			appPinnedDraft := resource.Reference{Kind: "application", ID: "105"}
			if _, err := specs.PutBindingWithOptions(ctx, specScope, "recovery", spec.Binding{
				Resource: appPinnedDraft, PolicyID: unpublishedPolicy.ID, PolicyRevisionID: &draftRev.ID, Enforcement: spec.EnforcementAudit,
			}, spec.BindingWriteOptions{AllowDraft: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appPinnedDraft},
			}); !errors.Is(err, runapp.ErrSpecNotPublished) {
				t.Fatalf("pinned draft binding must fail closed: got %v", err)
			}

			if _, err := store.db.ExecContext(ctx, "UPDATE policy SET lifecycle_state='ARCHIVED' WHERE policy_id=$1", init.Policy.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appUnbound},
			}); !errors.Is(err, runapp.ErrSpecNotPublished) {
				t.Fatalf("archived scene default policy must fail closed: got %v", err)
			}
			if _, err := store.db.ExecContext(ctx, "UPDATE policy SET lifecycle_state='ACTIVE' WHERE policy_id=$1", init.Policy.ID); err != nil {
				t.Fatal(err)
			}

			// 9. Verify ResolvePolicy / ResolvePolicySelection writes zero Runs and zero audit events.
			var auditCheckBefore int
			if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_event").Scan(&auditCheckBefore); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.ResolvePolicy(ctx, runScope, runapp.ResolvePolicyInput{
				SceneKey: "recovery", Resources: []resource.Reference{appAudit},
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Runs().ResolvePolicySelection(ctx, runScope, runapp.PolicySelectionResolveInput{
				SceneKey:       "recovery",
				ResourceGroups: [][]resource.Reference{{repoRef}, {appAudit}},
			}); err != nil {
				t.Fatal(err)
			}
			var runCount, auditAfter int
			if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM guardrail_run").Scan(&runCount); err != nil {
				t.Fatal(err)
			}
			if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_event").Scan(&auditAfter); err != nil {
				t.Fatal(err)
			}
			if runCount != 0 {
				t.Fatalf("resolve created %d runs, want 0", runCount)
			}
			if auditAfter != auditCheckBefore {
				t.Fatalf("resolve wrote %d audit events, want 0", auditAfter-auditCheckBefore)
			}
		})
	}
}
