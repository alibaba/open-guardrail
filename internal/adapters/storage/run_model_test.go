package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	runapp "github.com/alibaba/open-guardrail/internal/application/run"
	"github.com/alibaba/open-guardrail/internal/domain/resource"
	rundomain "github.com/alibaba/open-guardrail/internal/domain/run"
	specdomain "github.com/alibaba/open-guardrail/internal/domain/spec"
)

func TestPolicyRunSubmissionTransactions(t *testing.T) {
	for _, backend := range registeredDrivers() {
		t.Run(backend.name, func(t *testing.T) { testPolicyRunSubmissionTransactionsBackend(t, identityStore(t, backend.name)) })
	}
}
func testPolicyRunSubmissionTransactionsBackend(t *testing.T, store *Store) {
	ctx := context.Background()
	scope := runapp.Scope{WorkspaceID: "w", ProjectID: "p", ActorID: "agent"}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	digest := strings.Repeat("a", 64)
	canonical, specDigest, err := specdomain.Validate(sampleSpec)
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO workspace(workspace_id,name) VALUES('w','w')")
	exec("INSERT INTO project(project_id,workspace_id,name) VALUES('p',(SELECT id FROM workspace WHERE workspace_id='w'),'p')")
	exec("INSERT INTO scene(workspace_id,project_id,scene_key,name) VALUES((SELECT id FROM workspace WHERE workspace_id='w'),(SELECT id FROM project WHERE project_id='p'),'recovery','Recovery')")
	exec("INSERT INTO policy(policy_id,workspace_id,project_id,scene_key,name) VALUES('pol-1',(SELECT id FROM workspace WHERE workspace_id='w'),(SELECT id FROM project WHERE project_id='p'),'recovery','default')")
	exec("INSERT INTO policy_revision(policy_revision_id,policy_id,revision_number,yaml,canonical_json,digest,published_at,published_by,status,updated_by,updated_at) VALUES('rev-1',(SELECT id FROM policy WHERE policy_id='pol-1'),1,$1,$2,$3,$4,'admin','PUBLISHED','admin',$5)", sampleSpec, canonical, specDigest, store.driver.storedTime(1000), store.driver.storedTime(1000))
	exec("UPDATE policy SET active_revision_id=(SELECT id FROM policy_revision WHERE policy_revision_id='rev-1') WHERE policy_id='pol-1'")
	exec("UPDATE scene SET default_policy_id=(SELECT id FROM policy WHERE policy_id='pol-1') WHERE scene_key='recovery'")
	in := runapp.PolicyRunCreateInput{SceneKey: "recovery", BusinessID: "release/1001", ChangeSetJSON: "{}", ChangeSetDigest: digest, IdempotencyKey: "create-1", RequestDigest: digest, SubmissionTokenHash: digest, Now: 1000}
	in.References = []resource.RunReference{{Kind: "app", ID: "payment"}, {Kind: "repo", ID: "org/payment"}}
	run, created, _, err := store.Runs().CreatePolicyRun(ctx, scope, in)
	if err != nil || !created || run.BusinessID == nil || *run.BusinessID != in.BusinessID || run.PolicyRevisionID != "rev-1" || run.DeadlineAt != 87400 {
		t.Fatalf("run=%+v created=%v err=%v", run, created, err)
	}
	if len(run.References) != 2 {
		t.Fatalf("created references=%+v", run.References)
	}
	overview, err := store.Runs().Overview(ctx, scope)
	if err != nil || overview.More || len(overview.Items) != 1 || overview.Items[0].ID != run.ID || overview.Items[0].Status != "OPEN" || overview.Items[0].Decision != nil {
		t.Fatalf("read-only overview: %+v %v", overview, err)
	}
	if other, err := store.Runs().Overview(ctx, runapp.Scope{WorkspaceID: "other", ProjectID: "p"}); err != nil || len(other.Items) != 0 {
		t.Fatalf("other workspace: %+v %v", other, err)
	}
	loaded, err := store.Runs().GetPolicyRun(ctx, scope, run.ID)
	if err != nil || loaded.CreatedAt != in.Now || loaded.DeadlineAt != run.DeadlineAt || len(loaded.References) != 2 || loaded.References[0] != in.References[0] {
		t.Fatalf("loaded references=%+v err=%v", loaded.References, err)
	}
	if store.driver.name == "sqlite" {
		var stored string
		if err := store.db.QueryRowContext(ctx, "SELECT CAST(created_at AS TEXT) FROM guardrail_run WHERE run_id=$1", run.ID).Scan(&stored); err != nil || stored != time.Unix(in.Now, 0).In(time.Local).Format("2006-01-02 15:04:05") {
			t.Fatalf("SQLite run time is not stored in the local timezone: %q %v", stored, err)
		}
	}
	filtered, more, err := store.Runs().ListPolicyRuns(ctx, scope, runapp.RunFilter{SceneKey: "recovery", Status: "OPEN", ReferenceKind: "repo", ReferenceID: "org/payment"}, 1, 0, "", 1000)
	if err != nil || more || len(filtered) != 1 || filtered[0].ID != run.ID || len(filtered[0].References) != 2 {
		t.Fatalf("filtered=%+v more=%v err=%v", filtered, more, err)
	}
	if store.driver.name == "sqlite" {
		plan, err := store.db.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT gr.run_id FROM run_reference rr
		 JOIN guardrail_run gr ON gr.id=rr.run_id
		 WHERE rr.workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1)
		 AND rr.project_id=(SELECT id FROM project WHERE project_id=$2)
		 AND rr.ref_kind=$3 AND rr.ref_id=$4
		 AND (rr.run_created_at<$5 OR (rr.run_created_at=$6 AND rr.run_key<$7))
		 ORDER BY rr.run_created_at DESC,rr.run_key DESC LIMIT 2`, scope.WorkspaceID, scope.ProjectID, "repo", "org/payment", store.driver.storedTime(run.CreatedAt), store.driver.storedTime(run.CreatedAt), run.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Close()
		var details string
		for plan.Next() {
			var id, parent, unused int
			var detail string
			if err := plan.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			details += detail + "\n"
		}
		if !strings.Contains(details, "run_reference_lookup") || strings.Contains(details, "USE TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("reference page plan: %s", details)
		}
	}
	otherScope := scope
	otherScope.ProjectID = "other"
	if items, _, err := store.Runs().ListPolicyRuns(ctx, otherScope, runapp.RunFilter{ReferenceKind: "repo", ReferenceID: "org/payment"}, 10, 0, "", 1000); err != nil || len(items) != 0 {
		t.Fatalf("cross-project references=%+v err=%v", items, err)
	}
	explicit := in
	explicit.BusinessID = ""
	explicit.PolicyRevisionID = "rev-1"
	explicit.CanSelectRevision = true
	explicit.IdempotencyKey = "create-explicit"
	explicit.SubmissionTokenHash = strings.Repeat("b", 64)
	selected, selectedCreated, _, err := store.Runs().CreatePolicyRun(ctx, scope, explicit)
	if err != nil || !selectedCreated || selected.PolicyRevisionID != "rev-1" {
		t.Fatalf("explicit revision run=%+v created=%v err=%v", selected, selectedCreated, err)
	}
	replay, created, _, err := store.Runs().CreatePolicyRun(ctx, scope, in)
	if err != nil || created || replay.ID != run.ID || len(replay.References) != 2 {
		t.Fatalf("replay=%+v created=%v err=%v", replay, created, err)
	}
	changed := in
	changed.RequestDigest = strings.Repeat("b", 64)
	if _, _, _, err := store.Runs().CreatePolicyRun(ctx, scope, changed); !errors.Is(err, runapp.ErrIdempotencyConflict) {
		t.Fatalf("conflicting create: %v", err)
	}
	if _, err := store.Runs().ReplayPolicyRun(ctx, scope, "new-key", in.RequestDigest, in.Now); !errors.Is(err, runapp.ErrNotFound) {
		t.Fatalf("new key must miss: %v", err)
	}
	if _, err := store.Runs().ReplayPolicyRun(ctx, scope, in.IdempotencyKey, changed.RequestDigest, in.Now); !errors.Is(err, runapp.ErrIdempotencyConflict) {
		t.Fatalf("replayed idempotency conflict: %v", err)
	}
	submissionScope := scope
	submissionScope.SubmissionCredentialHash = digest
	snapshot := rundomain.SubmissionSnapshot{BaseSubmissionNo: 0, FinishRun: false, Verdict: "PASS", Summary: "healthy", Checks: []rundomain.CheckSnapshot{{CheckID: "readiness", Verdict: "PASS", Summary: "healthy", Evidence: []rundomain.Observation{{RequirementID: "health", ObservedAt: "2026-10-26T00:00:00.123456Z", QuerySummary: "checked app health", ResultSummary: "healthy"}, {RequirementID: "health", ObservedAt: "2026-10-26T00:01:00Z", QuerySummary: "checked host health", ResultSummary: "healthy"}}}}}
	first, created, err := store.Runs().SubmitSnapshot(ctx, submissionScope, run.ID, runapp.SnapshotSubmitInput{IdempotencyKey: "submit-1", Snapshot: snapshot, Now: fixedRunTime(1001)})
	if err != nil || !created || first.SubmissionNo != 1 || first.FinishRun {
		t.Fatalf("first=%+v created=%v err=%v", first, created, err)
	}
	if store.driver.name == "sqlite" {
		var observed string
		observedAt, err := time.Parse(time.RFC3339Nano, "2026-10-26T00:00:00.123456Z")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.db.QueryRowContext(ctx, "SELECT CAST(observed_at AS TEXT) FROM evidence WHERE submission_id=(SELECT id FROM submission WHERE submission_id=$1) AND query_summary='checked app health'", first.ID).Scan(&observed); err != nil || observed != observedAt.In(time.Local).Format("2006-01-02 15:04:05.999999") {
			t.Fatalf("SQLite observation lost subsecond precision: %q %v", observed, err)
		}
	}
	current, err := store.Runs().GetPolicyRun(ctx, scope, run.ID)
	if err != nil || current.Status != "OPEN" || current.LatestSubmissionNo != 1 {
		t.Fatalf("current=%+v err=%v", current, err)
	}
	stale := snapshot
	stale.Summary = "new observation"
	if _, _, err := store.Runs().SubmitSnapshot(ctx, submissionScope, run.ID, runapp.SnapshotSubmitInput{IdempotencyKey: "submit-stale", Snapshot: stale, Now: fixedRunTime(1002)}); !errors.Is(err, runapp.ErrBaseSubmissionMismatch) {
		t.Fatalf("stale submit: %v", err)
	}
	snapshot.BaseSubmissionNo = 1
	snapshot.FinishRun = true
	final, created, err := store.Runs().SubmitSnapshot(ctx, submissionScope, run.ID, runapp.SnapshotSubmitInput{IdempotencyKey: "submit-2", Snapshot: snapshot, Now: fixedRunTime(1003)})
	if err != nil || !created || final.SubmissionNo != 2 || !final.FinishRun {
		t.Fatalf("final=%+v created=%v err=%v", final, created, err)
	}
	current, err = store.Runs().GetPolicyRun(ctx, scope, run.ID)
	if err != nil || current.Status != "FINISHED" || current.LatestSubmissionNo != 2 || current.FinalSubmissionID == nil || *current.FinalSubmissionID != final.ID {
		t.Fatalf("finished=%+v err=%v", current, err)
	}

	report, err := runapp.New(store.Runs()).Report(ctx, scope, run.ID)
	if err != nil || report.FinalSubmission == nil || report.FinalSubmission.ID != final.ID || report.Run.FinalSubmissionID == nil || report.Revision.Digest != specDigest || len(report.FinalSubmission.Checks) != 1 || len(report.FinalSubmission.Checks[0].Evidence) != 2 {
		t.Fatalf("Run report failed: %+v %v", report, err)
	}
	if _, err := runapp.New(store.Runs()).Report(ctx, runapp.Scope{WorkspaceID: "w", ProjectID: "other"}, run.ID); !errors.Is(err, runapp.ErrNotFound) {
		t.Fatalf("cross-project report: %v", err)
	}
	stillFinished, err := store.Runs().RefreshPolicyRun(ctx, scope, run.ID, run.DeadlineAt+1000)
	if err != nil || stillFinished.Status != "FINISHED" || stillFinished.Decision == nil || *stillFinished.Decision != "ALLOW" {
		t.Fatalf("finished Run changed after deadline: %+v %v", stillFinished, err)
	}
	history, err := store.Runs().ListRunSubmissions(ctx, scope, run.ID, 1, 0)
	if err != nil || len(history.Items) != 1 || history.Items[0].ID != final.ID || history.NextBefore == nil || *history.NextBefore != 2 {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	older, err := store.Runs().ListRunSubmissions(ctx, scope, run.ID, 1, *history.NextBefore)
	if err != nil || len(older.Items) != 1 || older.Items[0].ID != first.ID || older.NextBefore != nil {
		t.Fatalf("older history=%+v err=%v", older, err)
	}
	for _, denied := range []runapp.Scope{{WorkspaceID: "other", ProjectID: "p"}, {WorkspaceID: "w", ProjectID: "other"}} {
		if _, err := store.Runs().ListRunSubmissions(ctx, denied, run.ID, 20, 0); !errors.Is(err, runapp.ErrNotFound) {
			t.Fatalf("cross-scope history err=%v", err)
		}
	}
	emptyHistory, err := store.Runs().ListRunSubmissions(ctx, scope, selected.ID, 20, 0)
	if err != nil || len(emptyHistory.Items) != 0 || emptyHistory.Items == nil {
		t.Fatalf("empty history=%+v err=%v", emptyHistory, err)
	}
	repeated, created, err := store.Runs().SubmitSnapshot(ctx, submissionScope, run.ID, runapp.SnapshotSubmitInput{IdempotencyKey: "submit-2", Snapshot: snapshot, Now: fixedRunTime(1004)})
	if err != nil || created || repeated.ID != final.ID {
		t.Fatalf("replayed=%+v created=%v err=%v", repeated, created, err)
	}
	if _, _, err := store.Runs().SubmitSnapshot(ctx, submissionScope, run.ID, runapp.SnapshotSubmitInput{IdempotencyKey: "submit-3", Snapshot: snapshot, Now: fixedRunTime(1005)}); !errors.Is(err, runapp.ErrCompleted) {
		t.Fatalf("new submission after finish: %v", err)
	}
	var result, decision string
	if err := store.db.QueryRowContext(ctx, "SELECT result_verdict,decision_verdict FROM guardrail_run WHERE run_id=$1", run.ID).Scan(&result, &decision); err != nil || result != "PASS" || decision != "ALLOW" {
		t.Fatalf("result=%s decision=%s err=%v", result, decision, err)
	}
	page, more, err := store.Runs().ListPolicyRuns(ctx, scope, runapp.RunFilter{SceneKey: "recovery", Status: "FINISHED", CreatedBy: scope.ActorID}, 10, 0, "", 1005)
	if err != nil || more || len(page) != 1 || page[0].ID != run.ID || page[0].Decision == nil || *page[0].Decision != "ALLOW" {
		t.Fatalf("finished page=%+v more=%v err=%v", page, more, err)
	}
	matching, _, err := store.Runs().ListPolicyRuns(ctx, scope, runapp.RunFilter{SceneKey: "recovery", Result: "PASS"}, 10, 0, "", 1005)
	if err != nil || len(matching) != 1 || matching[0].ID != run.ID {
		t.Fatalf("PASS filter=%+v err=%v", matching, err)
	}
	notMatching, _, err := store.Runs().ListPolicyRuns(ctx, scope, runapp.RunFilter{SceneKey: "recovery", Result: "BLOCKED"}, 10, 0, "", 1005)
	if err != nil || len(notMatching) != 0 {
		t.Fatalf("BLOCKED filter=%+v err=%v", notMatching, err)
	}
	next := in
	next.IdempotencyKey = "another-attempt"
	next.SubmissionTokenHash = strings.Repeat("c", 64)
	next.Now = 1006
	another, created, _, err := store.Runs().CreatePolicyRun(ctx, scope, next)
	if err != nil || !created || another.ID == run.ID {
		t.Fatalf("new key must create a separate Run: %v", err)
	}
	byBusinessID, more, err := store.Runs().ListPolicyRuns(ctx, scope, runapp.RunFilter{SceneKey: "recovery", BusinessID: in.BusinessID}, 10, 0, "", 1006)
	if err != nil || more || len(byBusinessID) != 2 || byBusinessID[0].ID != another.ID || byBusinessID[1].ID != run.ID || byBusinessID[0].BusinessID == nil || *byBusinessID[0].BusinessID != in.BusinessID {
		t.Fatalf("business page=%+v more=%v err=%v", byBusinessID, more, err)
	}

	for _, tc := range []struct {
		name      string
		scope     runapp.Scope
		filter    runapp.RunFilter
		now, want int64
	}{
		{"all", scope, runapp.RunFilter{}, 1006, 3},
		{"reference cursor", scope, runapp.RunFilter{ReferenceKind: "repo", ReferenceID: "org/payment"}, 1006, 3},
		{"business", scope, runapp.RunFilter{BusinessID: in.BusinessID}, 1006, 2},
		{"open", scope, runapp.RunFilter{SceneKey: "recovery", Status: "OPEN", CreatedBy: scope.ActorID}, 1006, 2},
		{"finished", scope, runapp.RunFilter{SceneKey: "recovery", BusinessID: in.BusinessID, Status: "FINISHED", Result: "PASS", Enforcement: run.Enforcement, CreatedBy: scope.ActorID, ReferenceKind: "repo", ReferenceID: "org/payment"}, 1006, 1},
		{"blocked", scope, runapp.RunFilter{Result: "BLOCKED"}, 1006, 0},
		{"other creator", scope, runapp.RunFilter{CreatedBy: "someone-else"}, 1006, 0},
		{"other project", otherScope, runapp.RunFilter{}, 1006, 0},
		{"open at deadline", scope, runapp.RunFilter{Status: "OPEN"}, 87400, 1},
		{"effective expiry", scope, runapp.RunFilter{Status: "EXPIRED", Result: "UNKNOWN", ReferenceKind: "repo", ReferenceID: "org/payment"}, 87400, 1},
		{"persisted expiry", scope, runapp.RunFilter{Status: "EXPIRED"}, 87400, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Count first: List persists overdue runs as it walks each page.
			total, err := store.Runs().CountPolicyRuns(ctx, tc.scope, tc.filter, tc.now)
			if err != nil || total != tc.want {
				t.Fatalf("count=%d want=%d err=%v", total, tc.want, err)
			}
			var at int64
			var id string
			seen := map[string]bool{}
			for {
				page, more, err := store.Runs().ListPolicyRuns(ctx, tc.scope, tc.filter, 1, at, id, tc.now)
				if err != nil {
					t.Fatal(err)
				}
				if len(page) == 0 && !more {
					break
				}
				if len(page) != 1 || seen[page[0].ID] {
					t.Fatalf("unexpected page: %+v", page)
				}
				at, id = page[0].CreatedAt, page[0].ID
				seen[id] = true
				if !more {
					break
				}
			}
			if int64(len(seen)) != total {
				t.Fatalf("listed %d distinct runs, count=%d", len(seen), total)
			}
		})
	}
}
