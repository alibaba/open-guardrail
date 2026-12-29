package spec

import (
	"context"
	"strings"

	"github.com/alibaba/open-guardrail/extension/resource"
)

// Repository writes enforce the persisted maintainer list in the same transaction.
func (s *Service) GetSceneModel(ctx context.Context, scope Scope, key string) (SceneModel, error) {
	return s.repository.GetSceneModel(ctx, scope, key)
}
func (s *Service) ListSceneModels(ctx context.Context, scope Scope) ([]SceneModel, error) {
	return s.repository.ListSceneModels(ctx, scope)
}
func (s *Service) GetPolicy(ctx context.Context, scope Scope, id string) (Policy, error) {
	if err := s.checkPolicyRead(ctx, scope, id); err != nil {
		return Policy{}, err
	}
	return s.repository.GetPolicy(ctx, scope, id)
}
func (s *Service) RenamePolicy(ctx context.Context, scope Scope, id, name string) (Policy, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return Policy{}, ErrInvalid
	}
	return s.repository.RenamePolicy(ctx, scope, id, name)
}
func (s *Service) GetPolicyRevision(ctx context.Context, scope Scope, id string) (PolicyRevision, error) {
	revision, err := s.repository.GetPolicyRevision(ctx, scope, id)
	if err != nil {
		return PolicyRevision{}, err
	}
	if err := s.checkPolicyRead(ctx, scope, revision.PolicyID); err != nil {
		return PolicyRevision{}, err
	}
	return revision, nil
}
func (s *Service) ListPolicies(ctx context.Context, scope Scope, sceneKey string) ([]Policy, error) {
	return s.repository.ListPolicies(ctx, scope, sceneKey)
}
func (s *Service) ListPolicyRevisions(ctx context.Context, scope Scope, policyID string, pageSize int, before int64) (RevisionPage, error) {
	if err := s.checkPolicyRead(ctx, scope, policyID); err != nil {
		return RevisionPage{}, err
	}
	return s.repository.ListPolicyRevisions(ctx, scope, policyID, pageSize, before)
}
func (s *Service) CreatePolicy(ctx context.Context, scope Scope, sceneKey, name, key string, refs ...resource.Reference) (Policy, bool, error) {
	return s.CreatePolicyWithSource(ctx, scope, sceneKey, name, key, PolicySource{}, refs...)
}
func (s *Service) CreatePolicyWithSource(ctx context.Context, scope Scope, sceneKey, name, key string, source PolicySource, refs ...resource.Reference) (Policy, bool, error) {
	if !source.Valid() {
		return Policy{}, false, ErrInvalid
	}
	if len(refs) > 0 && (len(refs) != 1 || !refs[0].Valid()) {
		return Policy{}, false, ErrInvalid
	}
	return s.repository.CreatePolicyWithSource(ctx, scope, sceneKey, name, key, source, refs...)
}
func (s *Service) SetPolicySource(ctx context.Context, scope Scope, policyID string, source PolicySource) (Policy, error) {
	if !source.Valid() {
		return Policy{}, ErrInvalid
	}
	return s.repository.SetPolicySource(ctx, scope, policyID, source)
}
func (s *Service) GetPolicyDraft(ctx context.Context, scope Scope, id string) (PolicyRevision, error) {
	if err := s.checkPolicyRead(ctx, scope, id); err != nil {
		return PolicyRevision{}, err
	}
	return s.repository.GetPolicyDraft(ctx, scope, id)
}
func (s *Service) SavePolicyDraft(ctx context.Context, scope Scope, id, yaml string) (PolicyRevision, error) {
	return s.repository.SavePolicyDraft(ctx, scope, id, yaml)
}
func (s *Service) ActivatePolicyRevision(ctx context.Context, scope Scope, policyID, revisionID string, expected *string) (Policy, error) {
	return s.repository.ActivatePolicyRevision(ctx, scope, policyID, revisionID, expected)
}
func (s *Service) SetDefaultPolicy(ctx context.Context, scope Scope, sceneKey string, policyID, expected *string, mode ...string) (SceneModel, error) {
	return s.repository.SetDefaultPolicy(ctx, scope, sceneKey, policyID, expected, mode...)
}
func (s *Service) SetSceneTTL(ctx context.Context, scope Scope, sceneKey string, ttl int64) (SceneModel, error) {
	return s.UpdateScene(ctx, scope, sceneKey, &ttl, nil)
}

func (s *Service) UpdateScene(ctx context.Context, scope Scope, sceneKey string, ttl *int64, plugins *resource.Plugins) (SceneModel, error) {
	if (ttl == nil && plugins == nil) || !plugins.Valid() || (ttl != nil && (*ttl < 1 || *ttl > 604800)) {
		return SceneModel{}, ErrInvalid
	}
	return s.repository.UpdateScene(ctx, scope, sceneKey, ttl, plugins)
}
func (s *Service) RenameScene(ctx context.Context, scope Scope, sceneKey, name string) (SceneModel, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return SceneModel{}, ErrInvalid
	}
	return s.repository.RenameScene(ctx, scope, sceneKey, name)
}
func (s *Service) DeleteScene(ctx context.Context, scope Scope, sceneKey string) error {
	return s.repository.DeleteScene(ctx, scope, sceneKey)
}
func (s *Service) DeactivatePolicyRevision(ctx context.Context, scope Scope, id, expected string) (Policy, error) {
	return s.repository.DeactivatePolicyRevision(ctx, scope, id, expected)
}

func (s *Service) SetPolicyArchived(ctx context.Context, scope Scope, id string, archived bool) (Policy, error) {
	return s.repository.SetPolicyArchived(ctx, scope, id, archived)
}
func (s *Service) checkPolicyRead(ctx context.Context, scope Scope, policyID string) error {
	if !strings.HasPrefix(scope.ActorID, "key:") {
		return nil
	}
	p, err := s.repository.GetPolicy(ctx, scope, policyID)
	if err != nil {
		return err
	}
	allowed, err := s.repository.CanAdmin(ctx, scope.ActorID, PolicyChain(scope, p.SceneKey, p.ID))
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}
