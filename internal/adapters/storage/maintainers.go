package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alibaba/open-guardrail/internal/application/spec"
)

type adminQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func listResourceAdmins(ctx context.Context, q adminQueryer, target spec.Target) ([]string, error) {
	if !target.Valid() {
		return nil, spec.ErrInvalid
	}
	rows, err := q.QueryContext(ctx, "SELECT actor_id FROM resource_admin WHERE resource_type=$1 AND resource_id=$2 ORDER BY actor_id", target.ResourceType, target.ResourceID)
	if err != nil {
		return nil, specError(err)
	}
	defer rows.Close()
	actors := []string{}
	for rows.Next() {
		var actor string
		if err := rows.Scan(&actor); err != nil {
			return nil, specError(err)
		}
		actors = append(actors, actor)
	}
	return actors, specError(rows.Err())
}

func (s *Specs) ListResourceAdmins(ctx context.Context, target spec.Target) ([]string, error) {
	return listResourceAdmins(ctx, s.db, target)
}

func (s *Specs) ListAdminResources(ctx context.Context, actorID string, resourceType spec.ResourceType) ([]string, error) {
	if !spec.ValidActorID(actorID) || !resourceType.Valid() {
		return nil, spec.ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, "SELECT resource_id FROM resource_admin WHERE actor_id=$1 AND resource_type=$2 ORDER BY resource_id", actorID, resourceType)
	if err != nil {
		return nil, specError(err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, specError(err)
		}
		ids = append(ids, id)
	}
	return ids, specError(rows.Err())
}

func canAdmin(ctx context.Context, q adminQueryer, actorID string, chain []spec.Target) (bool, error) {
	if !spec.ValidActorID(actorID) || len(chain) == 0 || len(chain) > 5 {
		return false, spec.ErrInvalid
	}
	args := []any{actorID}
	parts := make([]string, 0, len(chain))
	for _, target := range chain {
		if !target.Valid() {
			return false, spec.ErrInvalid
		}
		n := len(args) + 1
		parts = append(parts, "(resource_type=$"+strconv.Itoa(n)+" AND resource_id=$"+strconv.Itoa(n+1)+")")
		args = append(args, target.ResourceType, target.ResourceID)
	}
	var found int
	err := q.QueryRowContext(ctx, "SELECT 1 FROM resource_admin WHERE actor_id=$1 AND ("+strings.Join(parts, " OR ")+") LIMIT 1", args...).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return found == 1, specError(err)
}

func (s *Specs) CanAdmin(ctx context.Context, actorID string, chain []spec.Target) (bool, error) {
	return canAdmin(ctx, s.db, actorID, chain)
}

func insertCreatorAdmin(ctx context.Context, tx *sql.Tx, driver driverDefinition, scope spec.Scope, target spec.Target, now int64) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO resource_admin(resource_type,resource_id,actor_id,created_by,created_at) VALUES($1,$2,$3,$4,$5)", target.ResourceType, target.ResourceID, scope.ActorID, scope.ActorID, driver.storedTime(now))
	return specError(err)
}

func lockMaintainedPolicy(ctx context.Context, tx *sql.Tx, scope spec.Scope, id string) (spec.Policy, error) {
	p, err := lockPolicyModel(ctx, tx, scope, id)
	if err != nil {
		return spec.Policy{}, err
	}
	if !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, spec.PolicyChain(scope, p.SceneKey, id))
		if err != nil {
			return spec.Policy{}, err
		}
		if !allowed {
			return spec.Policy{}, spec.ErrForbidden
		}
	}
	return p, nil
}

func lockAdminTarget(ctx context.Context, tx *sql.Tx, scope spec.Scope, target spec.Target) ([]spec.Target, error) {
	if !target.Valid() {
		return nil, spec.ErrInvalid
	}
	var query string
	var args []any
	chain := []spec.Target{{ResourceType: spec.ResourcePlatform, ResourceID: "platform"}}
	switch target.ResourceType {
	case spec.ResourcePlatform:
		// The default workspace is prepared when storage opens and provides a
		// stable row lock for platform-wide grant changes.
		query = "UPDATE workspace SET name=name WHERE workspace_id='default'"
	case spec.ResourceWorkspace:
		// Scope selects the workspace being managed, even for a platform admin.
		// To grant access elsewhere, call with that workspace in the scope.
		if scope.WorkspaceID != target.ResourceID {
			return nil, spec.ErrNotFound
		}
		query, args = "UPDATE workspace SET name=name WHERE workspace_id=$1", []any{target.ResourceID}
		chain = append(chain, target)
	case spec.ResourceProject:
		// Scope must select the target project and its parent workspace.
		if scope.ProjectID != target.ResourceID {
			return nil, spec.ErrNotFound
		}
		query, args = "UPDATE project SET name=name WHERE project_id=$1 AND workspace_id=(SELECT id FROM workspace WHERE workspace_id=$2)", []any{target.ResourceID, scope.WorkspaceID}
		chain = append(chain, spec.Target{ResourceType: spec.ResourceWorkspace, ResourceID: scope.WorkspaceID}, target)
	case spec.ResourceScene:
		prefix := scope.ProjectID + ":"
		if !strings.HasPrefix(target.ResourceID, prefix) {
			return nil, spec.ErrNotFound
		}
		query, args = "UPDATE scene SET name=name WHERE scene_key=$1 AND project_id=(SELECT id FROM project WHERE project_id=$2) AND workspace_id=(SELECT id FROM workspace WHERE workspace_id=$3) AND deleted_at IS NULL", []any{strings.TrimPrefix(target.ResourceID, prefix), scope.ProjectID, scope.WorkspaceID}
		chain = append(chain, spec.Target{ResourceType: spec.ResourceWorkspace, ResourceID: scope.WorkspaceID}, spec.Target{ResourceType: spec.ResourceProject, ResourceID: scope.ProjectID}, target)
	case spec.ResourcePolicy:
		query, args = "UPDATE policy SET lifecycle_state=lifecycle_state WHERE policy_id=$1 AND project_id=(SELECT id FROM project WHERE project_id=$2) AND workspace_id=(SELECT id FROM workspace WHERE workspace_id=$3) AND EXISTS (SELECT 1 FROM scene s WHERE s.workspace_id=policy.workspace_id AND s.project_id=policy.project_id AND s.scene_key=policy.scene_key AND s.deleted_at IS NULL)", []any{target.ResourceID, scope.ProjectID, scope.WorkspaceID}
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, specError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return nil, specError(err)
	}
	if n == 0 {
		return nil, spec.ErrNotFound
	}
	if target.ResourceType == spec.ResourcePolicy {
		var sceneKey string
		if err := tx.QueryRowContext(ctx, "SELECT scene_key FROM policy WHERE policy_id=$1", target.ResourceID).Scan(&sceneKey); err != nil {
			return nil, specError(err)
		}
		chain = spec.PolicyChain(scope, sceneKey, target.ResourceID)
	}
	return chain, nil
}

func setResourceAdmins(ctx context.Context, tx *sql.Tx, driver driverDefinition, scope spec.Scope, target spec.Target, actors, expected []string) ([]string, error) {
	if !spec.ValidMaintainers(actors) || !spec.ValidActorID(scope.ActorID) || !target.Valid() {
		return nil, spec.ErrInvalid
	}
	chain, err := lockAdminTarget(ctx, tx, scope, target)
	if err != nil {
		return nil, err
	}
	if !scope.Unrestricted {
		allowed, err := canAdmin(ctx, tx, scope.ActorID, chain)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, spec.ErrForbidden
		}
	}
	before, err := listResourceAdmins(ctx, tx, target)
	if err != nil {
		return nil, err
	}
	if expected != nil && !slices.Equal(before, expected) {
		return nil, spec.ErrConflict
	}
	after := slices.Clone(actors)
	slices.Sort(after)
	if slices.Equal(before, after) {
		return after, nil
	}
	old, updated := make(map[string]bool, len(before)), make(map[string]bool, len(after))
	for _, actor := range before {
		old[actor] = true
	}
	for _, actor := range after {
		updated[actor] = true
	}
	for _, actor := range before {
		if !updated[actor] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM resource_admin WHERE resource_type=$1 AND resource_id=$2 AND actor_id=$3", target.ResourceType, target.ResourceID, actor); err != nil {
				return nil, specError(err)
			}
		}
	}
	now := time.Now().Unix()
	for _, actor := range after {
		if !old[actor] {
			if _, err := tx.ExecContext(ctx, "INSERT INTO resource_admin(resource_type,resource_id,actor_id,created_by,created_at) VALUES($1,$2,$3,$4,$5)", target.ResourceType, target.ResourceID, actor, scope.ActorID, driver.storedTime(now)); err != nil {
				return nil, specError(err)
			}
		}
	}
	details, _ := json.Marshal(struct {
		Before []string `json:"before"`
		After  []string `json:"after"`
	}{before, after})
	event := "resource_admins_updated"
	if target.ResourceType == spec.ResourcePolicy {
		event = "policy_maintainers_updated"
	}
	auditWorkspace, auditProject := scope.WorkspaceID, scope.ProjectID
	switch target.ResourceType {
	case spec.ResourcePlatform:
		auditWorkspace, auditProject = "", ""
	case spec.ResourceWorkspace:
		auditProject = ""
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO audit_event(event_type,actor_id,workspace_id,project_id,occurred_at,resource_type,resource_id,details_json) VALUES($1,$2,(SELECT id FROM workspace WHERE workspace_id=$3),(SELECT id FROM project WHERE project_id=$4),$5,$6,$7,$8)", event, scope.ActorID, auditWorkspace, auditProject, driver.storedTime(now), target.ResourceType, target.ResourceID, string(details)); err != nil {
		return nil, specError(err)
	}
	return after, nil
}

func (s *Specs) SetResourceAdmins(ctx context.Context, scope spec.Scope, target spec.Target, actors []string) ([]string, error) {
	return s.ReplaceResourceAdmins(ctx, scope, target, actors, nil)
}

func (s *Specs) ReplaceResourceAdmins(ctx context.Context, scope spec.Scope, target spec.Target, actors, expected []string) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, specError(err)
	}
	defer tx.Rollback()
	after, err := setResourceAdmins(ctx, tx, s.driver, scope, target, actors, expected)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, specError(err)
	}
	return after, nil
}

func (s *Specs) SetPolicyMaintainers(ctx context.Context, scope spec.Scope, id string, maintainers []string) (spec.Policy, error) {
	return s.ReplacePolicyMaintainers(ctx, scope, id, maintainers, nil)
}

func (s *Specs) ReplacePolicyMaintainers(ctx context.Context, scope spec.Scope, id string, maintainers, expected []string) (spec.Policy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return spec.Policy{}, specError(err)
	}
	defer tx.Rollback()
	after, err := setResourceAdmins(ctx, tx, s.driver, scope, spec.Target{ResourceType: spec.ResourcePolicy, ResourceID: id}, maintainers, expected)
	if err != nil {
		return spec.Policy{}, err
	}
	p, err := policyByID(ctx, tx, scope, id)
	if err != nil {
		return spec.Policy{}, err
	}
	if err := tx.Commit(); err != nil {
		return spec.Policy{}, specError(err)
	}
	p.Maintainers = after
	return p, nil
}
