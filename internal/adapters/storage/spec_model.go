package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/alibaba/open-guardrail/extension/resource"
	"strconv"
	"strings"
	"time"

	"github.com/alibaba/open-guardrail/internal/application/spec"
	opaque "github.com/alibaba/open-guardrail/internal/application/token"
	specdomain "github.com/alibaba/open-guardrail/internal/domain/spec"
)

func scanSceneModel(row scanner) (spec.SceneModel, error) {
	var m spec.SceneModel
	var defaultID, createdBy, updatedBy sql.NullString
	var createdAt, updatedAt nullUnixSecond
	var plugins []byte
	err := row.Scan(&m.Key, &m.Name, &defaultID, &m.DefaultEnforcement, &m.RunTTLSeconds, &plugins, &createdBy, &createdAt, &updatedBy, &updatedAt)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	if plugins != nil {
		if err := json.Unmarshal(plugins, &m.Plugins); err != nil || !m.Plugins.Valid() {
			return spec.SceneModel{}, spec.ErrUnavailable
		}
	}
	if defaultID.Valid {
		m.DefaultPolicyID = &defaultID.String
	} else {
		m.DefaultEnforcement = ""
	}
	if createdBy.Valid {
		m.CreatedBy = &createdBy.String
	}
	if createdAt.Valid {
		m.CreatedAt = &createdAt.Int64
	}
	if updatedBy.Valid {
		m.UpdatedBy = &updatedBy.String
	}
	if updatedAt.Valid {
		m.UpdatedAt = &updatedAt.Int64
	}
	return m, nil
}
func (s *Specs) GetSceneModel(ctx context.Context, scope spec.Scope, key string) (spec.SceneModel, error) {
	scene, err := scanSceneModel(s.db.QueryRowContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, key))
	if err != nil || scope.Unrestricted || scope.ActorID == "" {
		return scene, err
	}
	target := spec.Target{ResourceType: spec.ResourceScene, ResourceID: scope.ProjectID + ":" + key}
	scene.SceneAdmin, err = canAdmin(ctx, s.db, scope.ActorID, []spec.Target{target})
	return scene, err
}
func (s *Specs) ListSceneModels(ctx context.Context, scope spec.Scope) ([]spec.SceneModel, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND deleted_at IS NULL ORDER BY scene_key", scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return nil, specError(err)
	}
	defer rows.Close()
	result := []spec.SceneModel{}
	for rows.Next() {
		scene, err := scanSceneModel(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, scene)
	}
	if err := rows.Err(); err != nil {
		return nil, specError(err)
	}
	if len(result) == 0 || scope.Unrestricted || scope.ActorID == "" {
		return result, nil
	}
	// Fetch direct grants once. Policy maintainers and inherited roles are separate.
	ids, err := s.ListAdminResources(ctx, scope.ActorID, spec.ResourceScene)
	if err != nil {
		return nil, err
	}
	grants := make(map[string]bool, len(ids))
	for _, id := range ids {
		grants[id] = true
	}
	for i := range result {
		result[i].SceneAdmin = grants[scope.ProjectID+":"+result[i].Key]
	}
	return result, nil
}
func scanPolicyModel(row scanner) (spec.Policy, error) {
	var p spec.Policy
	var activeID, sourceKey, sourceJSON sql.NullString
	err := row.Scan(&p.ID, &p.SceneKey, &p.Name, &p.LifecycleState, &activeID, &sourceKey, &sourceJSON)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	if activeID.Valid {
		p.ActiveRevisionID = &activeID.String
	}
	if sourceKey.Valid {
		p.SourceKey = &sourceKey.String
	}
	if sourceJSON.Valid {
		p.SourceJSON = &sourceJSON.String
	}
	p.Maintainers = []string{}
	return p, nil
}

const policyModelColumns = "p.policy_id,p.scene_key,p.name,p.lifecycle_state,a.policy_revision_id,p.source_key,p.source_json"
const policyModelFrom = " FROM policy p JOIN scene s ON s.workspace_id=p.workspace_id AND s.project_id=p.project_id AND s.scene_key=p.scene_key AND s.deleted_at IS NULL LEFT JOIN policy_revision a ON a.id=p.active_revision_id"
const sceneModelColumns = "scene_key,name,(SELECT policy_id FROM policy WHERE id=scene.default_policy_id),default_enforcement,run_ttl_seconds,plugins_json,created_by,created_at,updated_by,updated_at"

func policyByID(ctx context.Context, q adminQueryer, scope spec.Scope, id string) (spec.Policy, error) {
	p, err := scanPolicyModel(q.QueryRowContext(ctx, "SELECT "+policyModelColumns+policyModelFrom+" WHERE p.policy_id=$1 AND p.workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2) AND p.project_id=(SELECT id FROM project WHERE project_id=$3)", id, scope.WorkspaceID, scope.ProjectID))
	if err != nil {
		return spec.Policy{}, err
	}
	p.Maintainers, err = listResourceAdmins(ctx, q, spec.Target{ResourceType: spec.ResourcePolicy, ResourceID: id})
	return p, err
}
func (s *Specs) GetPolicy(ctx context.Context, scope spec.Scope, id string) (spec.Policy, error) {
	return policyByID(ctx, s.db, scope, id)
}
func scanPolicyRevision(row scanner) (spec.PolicyRevision, error) {
	var r spec.PolicyRevision
	var metadata sql.NullString
	err := row.Scan(&r.ID, &r.PolicyID, &r.RevisionNumber, &r.YAML, &r.Digest, scanOptionalUnixSeconds(&r.PublishedAt), &r.PublishedBy, &r.Status, &r.UpdatedBy, scanUnixSeconds(&r.UpdatedAt), &metadata)
	if err != nil {
		return spec.PolicyRevision{}, specError(err)
	}
	if metadata.Valid {
		r.Metadata = json.RawMessage(metadata.String)
	}
	return r, nil
}

const revisionModelColumns = "r.policy_revision_id,p.policy_id,r.revision_number,r.yaml,r.digest,r.published_at,r.published_by,r.status,r.updated_by,r.updated_at,r.metadata_json"
const revisionModelFrom = " FROM policy_revision r JOIN policy p ON p.id=r.policy_id JOIN scene s ON s.workspace_id=p.workspace_id AND s.project_id=p.project_id AND s.scene_key=p.scene_key AND s.deleted_at IS NULL"

func revisionByID(ctx context.Context, q rowQueryer, scope spec.Scope, id string) (spec.PolicyRevision, error) {
	return scanPolicyRevision(q.QueryRowContext(ctx, "SELECT "+revisionModelColumns+revisionModelFrom+" WHERE r.policy_revision_id=$1 AND p.workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2) AND p.project_id=(SELECT id FROM project WHERE project_id=$3)", id, scope.WorkspaceID, scope.ProjectID))
}
func (s *Specs) GetPolicyRevision(ctx context.Context, scope spec.Scope, id string) (spec.PolicyRevision, error) {
	return revisionByID(ctx, s.db, scope, id)
}
func (s *Specs) RenamePolicy(ctx context.Context, scope spec.Scope, id, name string) (spec.Policy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	defer tx.Rollback()
	if _, err = lockMaintainedPolicy(ctx, tx, scope, id); err != nil {
		return spec.Policy{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE policy SET name=$1 WHERE policy_id=$2 AND workspace_id=(SELECT id FROM workspace WHERE workspace_id=$3) AND project_id=(SELECT id FROM project WHERE project_id=$4)", name, id, scope.WorkspaceID, scope.ProjectID); err != nil {
		return spec.Policy{}, specError(err)
	}
	if err = specAudit(ctx, tx, s.driver, scope, "policy_name_changed", "policy", id); err != nil {
		return spec.Policy{}, err
	}
	p, err := policyByID(ctx, tx, scope, id)
	if err != nil {
		return spec.Policy{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.Policy{}, specError(err)
	}
	return p, nil
}
func (s *Specs) ListPolicies(ctx context.Context, scope spec.Scope, sceneKey string) ([]spec.Policy, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+policyModelColumns+policyModelFrom+" WHERE p.workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND p.project_id=(SELECT id FROM project WHERE project_id=$2) AND p.scene_key=$3 ORDER BY p.policy_id", scope.WorkspaceID, scope.ProjectID, sceneKey)
	if err != nil {
		return nil, specError(err)
	}
	out := []spec.Policy{}
	for rows.Next() {
		p, err := scanPolicyModel(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, specError(err)
	}
	rows.Close()
	if len(out) == 0 {
		return out, nil
	}
	args := make([]any, len(out))
	placeholders := make([]string, len(out))
	indexes := make(map[string]int, len(out))
	for i := range out {
		args[i] = out[i].ID
		placeholders[i] = "$" + strconv.Itoa(i+1)
		indexes[out[i].ID] = i
	}
	admins, err := s.db.QueryContext(ctx, "SELECT resource_id,actor_id FROM resource_admin WHERE resource_type='policy' AND resource_id IN ("+strings.Join(placeholders, ",")+") ORDER BY resource_id,actor_id", args...)
	if err != nil {
		return nil, specError(err)
	}
	defer admins.Close()
	for admins.Next() {
		var id, actor string
		if err := admins.Scan(&id, &actor); err != nil {
			return nil, specError(err)
		}
		out[indexes[id]].Maintainers = append(out[indexes[id]].Maintainers, actor)
	}
	return out, specError(admins.Err())
}
func (s *Specs) ListPolicyRevisions(ctx context.Context, scope spec.Scope, policyID string, pageSize int, before int64) (spec.RevisionPage, error) {
	if pageSize < 1 || pageSize > 100 || before < 0 {
		return spec.RevisionPage{}, spec.ErrInvalid
	}
	if _, err := policyByID(ctx, s.db, scope, policyID); err != nil {
		return spec.RevisionPage{}, err
	}
	query := "SELECT r.policy_revision_id,p.policy_id,r.revision_number,r.digest,r.published_at,r.published_by FROM policy_revision r JOIN policy p ON p.id=r.policy_id JOIN scene s ON s.workspace_id=p.workspace_id AND s.project_id=p.project_id AND s.scene_key=p.scene_key AND s.deleted_at IS NULL WHERE p.policy_id=$1 AND r.status='PUBLISHED'"
	args := []any{policyID}
	if before > 0 {
		query += " AND r.revision_number<$2"
		args = append(args, before)
	}
	query += " ORDER BY r.revision_number DESC LIMIT $" + strconv.Itoa(len(args)+1)
	args = append(args, pageSize+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return spec.RevisionPage{}, specError(err)
	}
	defer rows.Close()
	page := spec.RevisionPage{Items: []spec.RevisionSummary{}}
	for rows.Next() {
		var item spec.RevisionSummary
		if err := rows.Scan(&item.ID, &item.PolicyID, &item.RevisionNumber, &item.Digest, scanUnixSeconds(&item.PublishedAt), &item.PublishedBy); err != nil {
			return spec.RevisionPage{}, specError(err)
		}
		if len(page.Items) == pageSize {
			cursor := page.Items[len(page.Items)-1].RevisionNumber
			page.NextBefore = &cursor
			break
		}
		page.Items = append(page.Items, item)
	}
	return page, specError(rows.Err())
}
func modelDigest(v string) string { sum := sha256.Sum256([]byte(v)); return hex.EncodeToString(sum[:]) }
func recordByKey(ctx context.Context, q rowQueryer, scope spec.Scope, operation, key string) (string, string, error) {
	var digest, resourceID string
	err := q.QueryRowContext(ctx, "SELECT request_digest,resource_id FROM idempotency_record WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND operation_type=$3 AND idempotency_key=$4", scope.WorkspaceID, scope.ProjectID, operation, key).Scan(&digest, &resourceID)
	if err != nil {
		return "", "", specError(err)
	}
	return digest, resourceID, nil
}
func insertRecord(ctx context.Context, tx *sql.Tx, driver driverDefinition, scope spec.Scope, operation, key, digest, resourceType, resourceID string, now int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO idempotency_record(workspace_id,project_id,operation_type,idempotency_key,request_digest,resource_type,resource_id,created_at)
 VALUES((SELECT id FROM workspace WHERE workspace_id=$1),(SELECT id FROM project WHERE project_id=$2),$3,$4,$5,$6,$7,$8)`, scope.WorkspaceID, scope.ProjectID, operation, key, digest, resourceType, resourceID, driver.storedTime(now))
	return specError(err)
}
func lockPolicyModel(ctx context.Context, tx *sql.Tx, scope spec.Scope, id string) (spec.Policy, error) {
	result, err := tx.ExecContext(ctx, "UPDATE policy SET lifecycle_state=lifecycle_state WHERE policy_id=$1 AND workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2) AND project_id=(SELECT id FROM project WHERE project_id=$3)", id, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	if n == 0 {
		return spec.Policy{}, spec.ErrNotFound
	}
	return policyByID(ctx, tx, scope, id)
}
func (s *Specs) CreatePolicy(ctx context.Context, scope spec.Scope, sceneKey, name, key string, refs ...resource.Reference) (spec.Policy, bool, error) {
	return s.CreatePolicyWithSource(ctx, scope, sceneKey, name, key, spec.PolicySource{}, refs...)
}
func (s *Specs) CreatePolicyWithSource(ctx context.Context, scope spec.Scope, sceneKey, name, key string, source spec.PolicySource, refs ...resource.Reference) (spec.Policy, bool, error) {
	if !spec.ValidActorID(scope.ActorID) || !source.Valid() {
		return spec.Policy{}, false, spec.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.Policy{}, false, specError(err)
	}
	defer tx.Rollback()
	if err = lockSpecProject(ctx, tx, scope); err != nil {
		return spec.Policy{}, false, err
	}
	if len(refs) > 1 || (len(refs) == 1 && !refs[0].Valid()) {
		return spec.Policy{}, false, spec.ErrInvalid
	}
	var digestSource *spec.PolicySource
	if source.Key != nil || source.JSON != nil {
		digestSource = &source
	}
	request, err := json.Marshal(struct {
		SceneKey string
		Name     string
		Refs     []resource.Reference
		Source   *spec.PolicySource `json:"Source,omitempty"`
	}{sceneKey, name, refs, digestSource})
	if err != nil {
		return spec.Policy{}, false, specError(err)
	}
	requestDigest := modelDigest(string(request))
	if digest, id, err := recordByKey(ctx, tx, scope, "policy:create", key); err == nil {
		if digest != requestDigest {
			return spec.Policy{}, false, spec.ErrConflict
		}
		p, err := policyByID(ctx, tx, scope, id)
		return p, false, err
	} else if !errors.Is(err, spec.ErrNotFound) {
		return spec.Policy{}, false, err
	}
	result, err := tx.ExecContext(ctx, "UPDATE scene SET name=name WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey)
	if err != nil {
		return spec.Policy{}, false, specError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return spec.Policy{}, false, specError(err)
	}
	if n == 0 {
		return spec.Policy{}, false, spec.ErrNotFound
	}
	// Policy creation (with or without an initial resource binding) does not
	// require Scene administration; the creator becomes a direct maintainer of
	// only the new Policy. External resource authorization is delegated to the
	// caller; an authorization extension is planned but not yet available.
	p := spec.Policy{ID: opaque.RandomToken("pol_"), SceneKey: sceneKey, Name: name, SourceKey: source.Key, SourceJSON: source.JSON, LifecycleState: "ACTIVE", Maintainers: []string{scope.ActorID}}
	if _, err = tx.ExecContext(ctx, "INSERT INTO policy(policy_id,workspace_id,project_id,scene_key,name,source_key,source_json) VALUES($1,(SELECT id FROM workspace WHERE workspace_id=$2),(SELECT id FROM project WHERE project_id=$3),$4,$5,$6,$7)", p.ID, scope.WorkspaceID, scope.ProjectID, sceneKey, name, optionalPolicySource(source.Key), optionalPolicySource(source.JSON)); err != nil {
		return spec.Policy{}, false, specError(err)
	}
	if err = insertCreatorAdmin(ctx, tx, s.driver, scope, spec.Target{ResourceType: spec.ResourcePolicy, ResourceID: p.ID}, time.Now().Unix()); err != nil {
		return spec.Policy{}, false, err
	}
	if len(refs) == 1 {
		if err = s.insertCreationBinding(ctx, tx, scope, sceneKey, p.ID, refs[0]); err != nil {
			return spec.Policy{}, false, err
		}
	}
	now := time.Now().Unix()
	if err = insertRecord(ctx, tx, s.driver, scope, "policy:create", key, requestDigest, "policy", p.ID, now); err != nil {
		return spec.Policy{}, false, err
	}
	if err = specAudit(ctx, tx, s.driver, scope, "policy_created", "policy", p.ID); err != nil {
		return spec.Policy{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return spec.Policy{}, false, specError(err)
	}
	return p, true, nil
}
func optionalPolicySource(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func (s *Specs) SetPolicySource(ctx context.Context, scope spec.Scope, policyID string, source spec.PolicySource) (spec.Policy, error) {
	if !source.Valid() {
		return spec.Policy{}, spec.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	defer tx.Rollback()
	if err = lockSpecProject(ctx, tx, scope); err != nil {
		return spec.Policy{}, err
	}
	if _, err = lockMaintainedPolicy(ctx, tx, scope, policyID); err != nil {
		return spec.Policy{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE policy SET source_key=$1,source_json=$2 WHERE policy_id=$3", optionalPolicySource(source.Key), optionalPolicySource(source.JSON), policyID); err != nil {
		return spec.Policy{}, specError(err)
	}
	if err = specAudit(ctx, tx, s.driver, scope, "policy_source_updated", "policy", policyID); err != nil {
		return spec.Policy{}, err
	}
	p, err := policyByID(ctx, tx, scope, policyID)
	if err != nil {
		return spec.Policy{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.Policy{}, specError(err)
	}
	return p, nil
}
func draftByPolicy(ctx context.Context, q rowQueryer, scope spec.Scope, id string) (spec.PolicyRevision, error) {
	return scanPolicyRevision(q.QueryRowContext(ctx, "SELECT "+revisionModelColumns+revisionModelFrom+" WHERE p.policy_id=$1 AND r.status='DRAFT' AND p.workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2) AND p.project_id=(SELECT id FROM project WHERE project_id=$3)", id, scope.WorkspaceID, scope.ProjectID))
}
func (s *Specs) GetPolicyDraft(ctx context.Context, scope spec.Scope, id string) (spec.PolicyRevision, error) {
	return draftByPolicy(ctx, s.db, scope, id)
}
func (s *Specs) SavePolicyDraft(ctx context.Context, scope spec.Scope, id, yaml string) (spec.PolicyRevision, error) {
	if len(yaml) > specdomain.MaxYAMLBytes {
		return spec.PolicyRevision{}, spec.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.PolicyRevision{}, specError(err)
	}
	defer tx.Rollback()
	if err = lockSpecProject(ctx, tx, scope); err != nil {
		return spec.PolicyRevision{}, err
	}
	policy, err := lockMaintainedPolicy(ctx, tx, scope, id)
	if err != nil {
		return spec.PolicyRevision{}, err
	}
	if policy.LifecycleState != "ACTIVE" {
		return spec.PolicyRevision{}, spec.ErrConflict
	}
	// Draft YAML may be incomplete; metadata.name is not the Policy identity.
	now := time.Now().Unix()
	inserted, err := tx.ExecContext(ctx, `INSERT INTO policy_revision(policy_revision_id,policy_id,status,yaml,updated_by,updated_at)
 SELECT $1,id,'DRAFT',$2,$3,$4 FROM policy WHERE policy_id=$5
 AND NOT EXISTS(SELECT 1 FROM policy_revision WHERE policy_id=policy.id AND status='DRAFT')`, opaque.RandomToken("rev_"), yaml, scope.ActorID, s.driver.storedTime(now), id)
	if err != nil {
		return spec.PolicyRevision{}, specError(err)
	}
	count, err := inserted.RowsAffected()
	if err != nil {
		return spec.PolicyRevision{}, specError(err)
	}
	if count == 0 {
		_, err = tx.ExecContext(ctx, `UPDATE policy_revision SET yaml=$1,canonical_json=NULL,digest=NULL,updated_by=$2,updated_at=$3
 WHERE policy_id=(SELECT id FROM policy WHERE policy_id=$4) AND status='DRAFT'`, yaml, scope.ActorID, s.driver.storedTime(now), id)
		if err != nil {
			return spec.PolicyRevision{}, specError(err)
		}
	}
	draft, err := draftByPolicy(ctx, tx, scope, id)
	if err != nil {
		return spec.PolicyRevision{}, err
	}
	if err = specAudit(ctx, tx, s.driver, scope, "policy_draft_saved", "revision", draft.ID); err != nil {
		return spec.PolicyRevision{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.PolicyRevision{}, specError(err)
	}
	return draft, nil
}
func (s *Specs) CommitPolicyRevision(ctx context.Context, scope spec.Scope, input spec.PublicationInput) (spec.PolicyRevision, bool, error) {
	if input.Now == nil {
		return spec.PolicyRevision{}, false, spec.ErrInvalid
	}
	policyID, yaml, key := input.PolicyID, input.YAML, input.IdempotencyKey
	operation, requestDigest := input.OperationType, input.RequestDigest
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.PolicyRevision{}, false, specError(err)
	}
	defer tx.Rollback()
	if err = lockSpecProject(ctx, tx, scope); err != nil {
		return spec.PolicyRevision{}, false, err
	}
	p, err := lockMaintainedPolicy(ctx, tx, scope, policyID)
	if err != nil {
		return spec.PolicyRevision{}, false, err
	}
	if digest, id, err := recordByKey(ctx, tx, scope, operation, key); err == nil {
		if digest != requestDigest {
			return spec.PolicyRevision{}, false, spec.ErrConflict
		}
		r, err := revisionByID(ctx, tx, scope, id)
		return r, false, err
	} else if !errors.Is(err, spec.ErrNotFound) {
		return spec.PolicyRevision{}, false, err
	}
	if p.LifecycleState != "ACTIVE" {
		return spec.PolicyRevision{}, false, spec.ErrConflict
	}
	// For Draft publication, yaml is the exact content the caller reviewed.
	// Compare under the Policy lock so another session cannot change what is published.
	var draft spec.PolicyRevision
	if input.FromDraft {
		draft, err = draftByPolicy(ctx, tx, scope, policyID)
		if errors.Is(err, spec.ErrNotFound) {
			return spec.PolicyRevision{}, false, spec.ErrConflict
		}
		if err != nil {
			return spec.PolicyRevision{}, false, err
		}
		if draft.YAML != yaml {
			return spec.PolicyRevision{}, false, spec.ErrConflict
		}
	}
	var last int64
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(revision_number),0) FROM policy_revision WHERE policy_id=(SELECT id FROM policy WHERE policy_id=$1) AND status='PUBLISHED'", policyID).Scan(&last); err != nil {
		return spec.PolicyRevision{}, false, specError(err)
	}
	number, now := last+1, input.Now()
	revision := spec.PolicyRevision{ID: opaque.RandomToken("rev_"), PolicyID: policyID, RevisionNumber: &number, YAML: yaml, Metadata: input.Metadata, Digest: &input.SpecDigest, PublishedAt: &now, PublishedBy: &scope.ActorID, Status: "PUBLISHED", UpdatedBy: scope.ActorID, UpdatedAt: now}
	var metadata any
	if len(input.Metadata) > 0 {
		metadata = string(input.Metadata)
	}
	var result sql.Result
	if input.FromDraft {
		revision.ID = draft.ID
		result, err = tx.ExecContext(ctx, `UPDATE policy_revision SET status='PUBLISHED',revision_number=$1,canonical_json=$2,digest=$3,
 published_at=$4,published_by=$5,updated_at=$6,updated_by=$7,metadata_json=$8
 WHERE policy_revision_id=$9 AND status='DRAFT'`, revision.RevisionNumber, input.CanonicalJSON, input.SpecDigest, s.driver.storedOptionalTime(revision.PublishedAt), scope.ActorID, s.driver.storedTime(revision.UpdatedAt), revision.UpdatedBy, metadata, revision.ID)
	} else {
		result, err = tx.ExecContext(ctx, `INSERT INTO policy_revision(policy_revision_id,policy_id,status,revision_number,yaml,canonical_json,digest,published_at,published_by,updated_at,updated_by,metadata_json)
 VALUES($1,(SELECT id FROM policy WHERE policy_id=$2),'PUBLISHED',$3,$4,$5,$6,$7,$8,$9,$10,$11)`, revision.ID, policyID, revision.RevisionNumber, yaml, input.CanonicalJSON, input.SpecDigest, s.driver.storedOptionalTime(revision.PublishedAt), scope.ActorID, s.driver.storedTime(revision.UpdatedAt), revision.UpdatedBy, metadata)
	}
	if err != nil {
		return spec.PolicyRevision{}, false, specError(err)
	}
	if input.FromDraft {
		count, err := result.RowsAffected()
		if err != nil {
			return spec.PolicyRevision{}, false, specError(err)
		}
		if count != 1 {
			return spec.PolicyRevision{}, false, spec.ErrConflict
		}
	}
	if err = insertRecord(ctx, tx, s.driver, scope, operation, key, requestDigest, "revision", revision.ID, *revision.PublishedAt); err != nil {
		return spec.PolicyRevision{}, false, err
	}
	if err = specAudit(ctx, tx, s.driver, scope, "policy_revision_published", "revision", revision.ID); err != nil {
		return spec.PolicyRevision{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return spec.PolicyRevision{}, false, specError(err)
	}
	return revision, true, nil
}
func (s *Specs) ActivatePolicyRevision(ctx context.Context, scope spec.Scope, policyID, revisionID string, expected *string) (spec.Policy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	defer tx.Rollback()
	if err = lockSpecProject(ctx, tx, scope); err != nil {
		return spec.Policy{}, err
	}
	p, err := lockMaintainedPolicy(ctx, tx, scope, policyID)
	if err != nil {
		return spec.Policy{}, err
	}
	if p.LifecycleState != "ACTIVE" || !sameOptionalID(p.ActiveRevisionID, expected) {
		return spec.Policy{}, spec.ErrConflict
	}
	r, err := revisionByID(ctx, tx, scope, revisionID)
	if err != nil {
		return spec.Policy{}, err
	}
	if r.PolicyID != policyID {
		return spec.Policy{}, spec.ErrNotFound
	}
	if r.Status != "PUBLISHED" {
		return spec.Policy{}, spec.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, "UPDATE policy SET active_revision_id=(SELECT id FROM policy_revision WHERE policy_revision_id=$1 AND status='PUBLISHED') WHERE policy_id=$2", revisionID, policyID); err != nil {
		return spec.Policy{}, specError(err)
	}
	if err = specAudit(ctx, tx, s.driver, scope, "policy_revision_activated", "policy", policyID); err != nil {
		return spec.Policy{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.Policy{}, specError(err)
	}
	p.ActiveRevisionID = &revisionID
	return p, nil
}
func sameOptionalID(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
func (s *Specs) SetDefaultPolicy(ctx context.Context, scope spec.Scope, sceneKey string, policyID, expected *string, mode ...string) (spec.SceneModel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE scene SET name=name WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	if n == 0 {
		return spec.SceneModel{}, spec.ErrNotFound
	}
	if !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, spec.SceneChain(scope, sceneKey))
		if err != nil {
			return spec.SceneModel{}, err
		}
		if !allowed {
			return spec.SceneModel{}, spec.ErrForbidden
		}
	}
	scene, err := scanSceneModel(tx.QueryRowContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey))
	if err != nil {
		return spec.SceneModel{}, err
	}
	if !sameOptionalID(scene.DefaultPolicyID, expected) {
		return spec.SceneModel{}, spec.ErrConflict
	}
	if policyID != nil {
		p, err := policyByID(ctx, tx, scope, *policyID)
		if err != nil {
			return spec.SceneModel{}, err
		}
		if p.SceneKey != sceneKey || p.LifecycleState != "ACTIVE" || p.ActiveRevisionID == nil {
			return spec.SceneModel{}, spec.ErrConflict
		}
	}
	enforcement := scene.DefaultEnforcement
	if policyID == nil || scene.DefaultPolicyID == nil {
		enforcement = spec.EnforcementAudit
	}
	if len(mode) > 0 {
		if len(mode) != 1 || policyID == nil || !spec.ValidEnforcement(mode[0]) {
			return spec.SceneModel{}, spec.ErrInvalid
		}
		enforcement = mode[0]
	}
	if _, err = tx.ExecContext(ctx, "UPDATE scene SET default_policy_id=(SELECT id FROM policy WHERE policy_id=$1),default_enforcement=$2,updated_by=$3,updated_at=$4 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$5) AND project_id=(SELECT id FROM project WHERE project_id=$6) AND scene_key=$7 AND deleted_at IS NULL", policyID, enforcement, scope.ActorID, s.driver.storedTime(time.Now().Unix()), scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
		return spec.SceneModel{}, specError(err)
	}
	if err = specAudit(ctx, tx, s.driver, scope, "scene_default_policy_changed", "scene", sceneKey); err != nil {
		return spec.SceneModel{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.SceneModel{}, specError(err)
	}
	return s.GetSceneModel(ctx, scope, sceneKey)
}
func (s *Specs) SetSceneTTL(ctx context.Context, scope spec.Scope, sceneKey string, ttl int64) (spec.SceneModel, error) {
	return s.UpdateScene(ctx, scope, sceneKey, &ttl, nil)
}

func scenePluginsJSON(p *resource.Plugins) any {
	if p == nil || (p.ChangeSet == nil && p.BindingCandidates == nil) {
		return nil
	}
	data, _ := json.Marshal(p)
	return string(data)
}

func (s *Specs) UpdateScene(ctx context.Context, scope spec.Scope, sceneKey string, ttl *int64, plugins *resource.Plugins) (spec.SceneModel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE scene SET name=name WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	if n == 0 {
		return spec.SceneModel{}, spec.ErrNotFound
	}
	if !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, spec.SceneChain(scope, sceneKey))
		if err != nil {
			return spec.SceneModel{}, err
		}
		if !allowed {
			return spec.SceneModel{}, spec.ErrForbidden
		}
	}
	const where = " WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2) AND project_id=(SELECT id FROM project WHERE project_id=$3) AND scene_key=$4 AND deleted_at IS NULL"
	if ttl != nil {
		if _, err = tx.ExecContext(ctx, "UPDATE scene SET run_ttl_seconds=$1"+where, *ttl, scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
			return spec.SceneModel{}, specError(err)
		}
		if err = specAudit(ctx, tx, s.driver, scope, "scene_ttl_changed", "scene", sceneKey); err != nil {
			return spec.SceneModel{}, err
		}
	}
	if plugins != nil {
		if _, err = tx.ExecContext(ctx, "UPDATE scene SET plugins_json=$1"+where, scenePluginsJSON(plugins), scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
			return spec.SceneModel{}, specError(err)
		}
		if err = specAudit(ctx, tx, s.driver, scope, "scene_plugins_changed", "scene", sceneKey); err != nil {
			return spec.SceneModel{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE scene SET updated_by=$1,updated_at=$2 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$3) AND project_id=(SELECT id FROM project WHERE project_id=$4) AND scene_key=$5 AND deleted_at IS NULL", scope.ActorID, s.driver.storedTime(time.Now().Unix()), scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
		return spec.SceneModel{}, specError(err)
	}
	scene, err := scanSceneModel(tx.QueryRowContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey))
	if err != nil {
		return spec.SceneModel{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.SceneModel{}, specError(err)
	}
	return scene, nil
}
func (s *Specs) RenameScene(ctx context.Context, scope spec.Scope, sceneKey, name string) (spec.SceneModel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE scene SET name=$1,updated_by=$2,updated_at=$3 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$4) AND project_id=(SELECT id FROM project WHERE project_id=$5) AND scene_key=$6 AND deleted_at IS NULL", name, scope.ActorID, s.driver.storedTime(time.Now().Unix()), scope.WorkspaceID, scope.ProjectID, sceneKey)
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return spec.SceneModel{}, specError(err)
	}
	if changed == 0 {
		return spec.SceneModel{}, spec.ErrNotFound
	}
	if !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, spec.SceneChain(scope, sceneKey))
		if err != nil {
			return spec.SceneModel{}, err
		}
		if !allowed {
			return spec.SceneModel{}, spec.ErrForbidden
		}
	}
	if err = specAudit(ctx, tx, s.driver, scope, "scene_name_changed", "scene", sceneKey); err != nil {
		return spec.SceneModel{}, err
	}
	scene, err := scanSceneModel(tx.QueryRowContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey))
	if err != nil {
		return spec.SceneModel{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.SceneModel{}, specError(err)
	}
	return scene, nil
}
func (s *Specs) SetPolicyArchived(ctx context.Context, scope spec.Scope, id string, archived bool) (spec.Policy, error) {
	return s.updatePolicyAvailability(ctx, scope, id, archived, nil)
}

func (s *Specs) DeactivatePolicyRevision(ctx context.Context, scope spec.Scope, id, expected string) (spec.Policy, error) {
	return s.updatePolicyAvailability(ctx, scope, id, false, &expected)
}

// A non-nil expected revision requests deactivation without changing lifecycle state.
func (s *Specs) updatePolicyAvailability(ctx context.Context, scope spec.Scope, id string, archived bool, expected *string) (spec.Policy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	defer tx.Rollback()
	current, err := policyByID(ctx, tx, scope, id)
	if err != nil {
		return spec.Policy{}, err
	}
	// Default-policy changes and Run creation lock Scene first.
	if _, err = tx.ExecContext(ctx, "UPDATE scene SET name=name WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, current.SceneKey); err != nil {
		return spec.Policy{}, specError(err)
	}
	p, err := lockMaintainedPolicy(ctx, tx, scope, id)
	if err != nil {
		return spec.Policy{}, err
	}
	state := "ACTIVE"
	event := "policy_unarchived"
	if archived {
		state = "ARCHIVED"
		event = "policy_archived"
	}
	if expected != nil {
		if p.LifecycleState != "ACTIVE" || p.ActiveRevisionID == nil || *p.ActiveRevisionID != *expected {
			return spec.Policy{}, spec.ErrConflict
		}
		event = "policy_revision_deactivated"
	} else if p.LifecycleState == state {
		return p, nil
	}
	if archived || expected != nil {
		var defaultID sql.NullString
		if err = tx.QueryRowContext(ctx, "SELECT (SELECT policy_id FROM policy WHERE id=scene.default_policy_id) FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, p.SceneKey).Scan(&defaultID); err != nil {
			return spec.Policy{}, specError(err)
		}
		if defaultID.Valid && defaultID.String == id {
			return spec.Policy{}, spec.ErrConflict
		}
		var bindingCount int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM policy_binding b JOIN policy p ON p.id=b.policy_id
 WHERE b.workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1)
 AND b.project_id=(SELECT id FROM project WHERE project_id=$2)
 AND b.scene_key=$3 AND p.policy_id=$4`, scope.WorkspaceID, scope.ProjectID, p.SceneKey, id).Scan(&bindingCount); err != nil {
			return spec.Policy{}, specError(err)
		}
		if bindingCount > 0 {
			return spec.Policy{}, spec.ErrConflict
		}
	}
	if expected != nil {
		_, err = tx.ExecContext(ctx, "UPDATE policy SET active_revision_id=NULL WHERE policy_id=$1", id)
		p.ActiveRevisionID = nil
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE policy SET lifecycle_state=$1 WHERE policy_id=$2", state, id)
	}
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	if err = specAudit(ctx, tx, s.driver, scope, event, "policy", id); err != nil {
		return spec.Policy{}, err
	}
	if err = tx.Commit(); err != nil {
		return spec.Policy{}, specError(err)
	}
	p.LifecycleState = state
	return p, nil
}

// CommitSceneInitialization atomically creates the initial Policy and its first active
// Revision. An existing uninitialized Scene may be initialized once.
func (s *Specs) CommitSceneInitialization(ctx context.Context, scope spec.Scope, input spec.InitializationInput) (spec.InitializedScene, bool, error) {
	if !spec.ValidActorID(scope.ActorID) {
		return spec.InitializedScene{}, false, spec.ErrInvalid
	}
	if input.Now == nil {
		return spec.InitializedScene{}, false, spec.ErrInvalid
	}
	sceneKey, sceneName, policyName, yaml, key := input.SceneKey, input.SceneName, input.PolicyName, input.YAML, input.IdempotencyKey
	canonical, specDigest, requestDigest := input.CanonicalJSON, input.SpecDigest, input.RequestDigest
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.InitializedScene{}, false, specError(err)
	}
	defer tx.Rollback()
	if err = lockSpecProject(ctx, tx, scope); err != nil {
		return spec.InitializedScene{}, false, err
	}
	if digest, id, err := recordByKey(ctx, tx, scope, "scene:initialize", key); err == nil {
		if digest != requestDigest {
			return spec.InitializedScene{}, false, spec.ErrConflict
		}
		scene, err := scanSceneModel(tx.QueryRowContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey))
		if err != nil {
			return spec.InitializedScene{}, false, err
		}
		policy, err := policyByID(ctx, tx, scope, id)
		if err != nil {
			return spec.InitializedScene{}, false, err
		}
		revision, err := scanPolicyRevision(tx.QueryRowContext(ctx, "SELECT "+revisionModelColumns+revisionModelFrom+" WHERE p.policy_id=$1 AND r.status='PUBLISHED' AND r.revision_number=1", id))
		if err != nil {
			return spec.InitializedScene{}, false, err
		}
		return spec.InitializedScene{Scene: scene, Policy: policy, Revision: revision}, false, nil
	} else if !errors.Is(err, spec.ErrNotFound) {
		return spec.InitializedScene{}, false, err
	}
	now := input.Now()
	insertScene := "INSERT INTO scene(workspace_id,project_id,scene_key,name,created_by,created_at,updated_by,updated_at) VALUES((SELECT id FROM workspace WHERE workspace_id=$1),(SELECT id FROM project WHERE project_id=$2),$3,$4,$5,$6,$7,$8)"
	insertScene += s.driver.conflictClause("workspace_id,project_id,scene_key")
	sceneInsert, err := tx.ExecContext(ctx, insertScene, scope.WorkspaceID, scope.ProjectID, sceneKey, sceneName, scope.ActorID, s.driver.storedTime(now), scope.ActorID, s.driver.storedTime(now))
	if err != nil && !(s.driver.isDuplicate(err)) {
		return spec.InitializedScene{}, false, specError(err)
	}
	newScene := false
	if err == nil {
		inserted, countErr := sceneInsert.RowsAffected()
		if countErr != nil {
			return spec.InitializedScene{}, false, specError(countErr)
		}
		if inserted > 0 {
			newScene = true
			if err = insertCreatorAdmin(ctx, tx, s.driver, scope, spec.Target{ResourceType: spec.ResourceScene, ResourceID: scope.ProjectID + ":" + sceneKey}, input.Now()); err != nil {
				return spec.InitializedScene{}, false, err
			}
		}
	}
	// Serialize different keys trying to initialize the same Scene.
	if _, err = tx.ExecContext(ctx, "UPDATE scene SET name=name WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
		return spec.InitializedScene{}, false, specError(err)
	}
	scene, err := scanSceneModel(tx.QueryRowContext(ctx, "SELECT "+sceneModelColumns+" FROM scene WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 AND deleted_at IS NULL", scope.WorkspaceID, scope.ProjectID, sceneKey))
	if err != nil {
		return spec.InitializedScene{}, false, err
	}
	if scene.DefaultPolicyID != nil {
		return spec.InitializedScene{}, false, spec.ErrSceneAlreadyInitialized
	}
	// A Scene with bindings only, or a cleared fallback, is still initialized.
	if !newScene {
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM policy
 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1)
 AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3 LIMIT 1`,
			scope.WorkspaceID, scope.ProjectID, sceneKey).Scan(&exists)
		if err == nil {
			return spec.InitializedScene{}, false, spec.ErrSceneAlreadyInitialized
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return spec.InitializedScene{}, false, specError(err)
		}
	}
	if !newScene && !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, spec.SceneChain(scope, sceneKey))
		if err != nil {
			return spec.InitializedScene{}, false, err
		}
		if !allowed {
			return spec.InitializedScene{}, false, spec.ErrForbidden
		}
	}
	policy := spec.Policy{ID: opaque.RandomToken("pol_"), SceneKey: sceneKey, Name: policyName, LifecycleState: "ACTIVE", Maintainers: []string{scope.ActorID}}
	number := int64(1)
	revision := spec.PolicyRevision{ID: opaque.RandomToken("rev_"), PolicyID: policy.ID, RevisionNumber: &number, YAML: yaml, Digest: &specDigest, PublishedAt: &now, PublishedBy: &scope.ActorID, Status: "PUBLISHED", UpdatedBy: scope.ActorID, UpdatedAt: now}
	if _, err = tx.ExecContext(ctx, "INSERT INTO policy(policy_id,workspace_id,project_id,scene_key,name) VALUES($1,(SELECT id FROM workspace WHERE workspace_id=$2),(SELECT id FROM project WHERE project_id=$3),$4,$5)", policy.ID, scope.WorkspaceID, scope.ProjectID, sceneKey, policyName); err != nil {
		return spec.InitializedScene{}, false, specError(err)
	}
	if err = insertCreatorAdmin(ctx, tx, s.driver, scope, spec.Target{ResourceType: spec.ResourcePolicy, ResourceID: policy.ID}, now); err != nil {
		return spec.InitializedScene{}, false, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO policy_revision(policy_revision_id,policy_id,status,revision_number,yaml,canonical_json,digest,published_at,published_by,updated_at,updated_by) VALUES($1,(SELECT id FROM policy WHERE policy_id=$2),'PUBLISHED',1,$3,$4,$5,$6,$7,$8,$9)", revision.ID, policy.ID, yaml, canonical, specDigest, s.driver.storedTime(now), scope.ActorID, s.driver.storedTime(revision.UpdatedAt), revision.UpdatedBy); err != nil {
		return spec.InitializedScene{}, false, specError(err)
	}
	if _, err = tx.ExecContext(ctx, "UPDATE policy SET active_revision_id=(SELECT id FROM policy_revision WHERE policy_revision_id=$1 AND status='PUBLISHED') WHERE policy_id=$2", revision.ID, policy.ID); err != nil {
		return spec.InitializedScene{}, false, specError(err)
	}
	if input.SetAsDefault {
		scene.DefaultEnforcement, _ = spec.NormalizeEnforcement(input.DefaultEnforcement)
		if _, err = tx.ExecContext(ctx, "UPDATE scene SET default_policy_id=(SELECT id FROM policy WHERE policy_id=$1),default_enforcement=$2 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$3) AND project_id=(SELECT id FROM project WHERE project_id=$4) AND scene_key=$5 AND deleted_at IS NULL", policy.ID, scene.DefaultEnforcement, scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
			return spec.InitializedScene{}, false, specError(err)
		}
		scene.DefaultPolicyID = &policy.ID
	}
	if input.Plugins != nil {
		value := scenePluginsJSON(input.Plugins)
		if _, err = tx.ExecContext(ctx, "UPDATE scene SET plugins_json=$1 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2) AND project_id=(SELECT id FROM project WHERE project_id=$3) AND scene_key=$4 AND deleted_at IS NULL", value, scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
			return spec.InitializedScene{}, false, specError(err)
		}
		scene.Plugins = nil
		if value != nil {
			scene.Plugins = input.Plugins
		}
	}
	if err = insertRecord(ctx, tx, s.driver, scope, "scene:initialize", key, requestDigest, "policy", policy.ID, now); err != nil {
		return spec.InitializedScene{}, false, err
	}
	if err = specAudit(ctx, tx, s.driver, scope, "scene_initialized", "scene", sceneKey); err != nil {
		return spec.InitializedScene{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return spec.InitializedScene{}, false, specError(err)
	}
	policy.ActiveRevisionID = &revision.ID
	return spec.InitializedScene{Scene: scene, Policy: policy, Revision: revision}, true, nil
}

// lockSpecProject serializes idempotent management writes before their first
// read. A key is scoped to the project and operation, not the target Policy.
// Always acquire this lock before Scene or Policy locks to keep one lock order.
func lockSpecProject(ctx context.Context, tx *sql.Tx, scope spec.Scope) error {
	result, err := tx.ExecContext(ctx, "UPDATE project SET name=name WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1) AND project_id=$2", scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return specError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return specError(err)
	}
	if n == 0 {
		return spec.ErrNotFound
	}
	return nil
}

// DeleteScene retains the Scene and its policies and Runs for audit, while removing them from management reads.
func (s *Specs) DeleteScene(ctx context.Context, scope spec.Scope, sceneKey string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return specError(err)
	}
	defer tx.Rollback()
	deletedAt := s.driver.storedTime(time.Now().Unix())
	result, err := tx.ExecContext(ctx, "UPDATE scene SET deleted_at=$1,updated_by=$2,updated_at=$3 WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$4) AND project_id=(SELECT id FROM project WHERE project_id=$5) AND scene_key=$6 AND deleted_at IS NULL", deletedAt, scope.ActorID, deletedAt, scope.WorkspaceID, scope.ProjectID, sceneKey)
	if err != nil {
		return specError(err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return specError(err)
	}
	if changed == 0 {
		return spec.ErrNotFound
	}
	if !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, spec.SceneChain(scope, sceneKey))
		if err != nil {
			return err
		}
		if !allowed {
			return spec.ErrForbidden
		}
	}
	// Resource administrators are indexed separately from the soft-deleted Scene.
	// Remove child Policy grants by their globally unique IDs in the same transaction.
	if _, err := tx.ExecContext(ctx, `DELETE FROM resource_admin WHERE resource_type='policy' AND resource_id IN
		(SELECT policy_id FROM policy WHERE workspace_id=(SELECT id FROM workspace WHERE workspace_id=$1)
		 AND project_id=(SELECT id FROM project WHERE project_id=$2) AND scene_key=$3)`,
		scope.WorkspaceID, scope.ProjectID, sceneKey); err != nil {
		return specError(err)
	}
	// Scene resource IDs omit workspace ID. Keep grants if another live workspace
	// still uses the same project/scene identifier.
	if _, err := tx.ExecContext(ctx, `DELETE FROM resource_admin WHERE resource_type='scene' AND resource_id=$1
		AND NOT EXISTS (SELECT 1 FROM scene s JOIN project p ON p.id=s.project_id
		 WHERE p.project_id=$2 AND s.scene_key=$3 AND s.deleted_at IS NULL)`,
		scope.ProjectID+":"+sceneKey, scope.ProjectID, sceneKey); err != nil {
		return specError(err)
	}
	if err := specAudit(ctx, tx, s.driver, scope, "scene_deleted", "scene", sceneKey); err != nil {
		return err
	}
	return specError(tx.Commit())
}
