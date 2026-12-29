package spec

import (
	"context"

	"github.com/alibaba/open-guardrail/extension/resource"
)

// Repository defines the persistence boundary independently of the SQL adapter.
type Repository interface {
	CanAdmin(context.Context, string, []Target) (bool, error)
	ListResourceAdmins(context.Context, Target) ([]string, error)
	ListAdminResources(context.Context, string, ResourceType) ([]string, error)
	ReplaceResourceAdmins(context.Context, Scope, Target, []string, []string) ([]string, error)
	ReplacePolicyMaintainers(context.Context, Scope, string, []string, []string) (Policy, error)
	RenamePolicy(context.Context, Scope, string, string) (Policy, error)
	PutBindingWithOptions(context.Context, Scope, string, Binding, BindingWriteOptions) (Binding, error)
	DeleteBinding(context.Context, Scope, string, resource.Reference) error
	ListBindings(context.Context, Scope, string, int, *resource.Reference) (BindingPage, error)
	GetSceneModel(ctx context.Context, scope Scope, key string) (SceneModel, error)
	ListSceneModels(ctx context.Context, scope Scope) ([]SceneModel, error)
	GetPolicy(ctx context.Context, scope Scope, id string) (Policy, error)
	GetPolicyRevision(ctx context.Context, scope Scope, id string) (PolicyRevision, error)
	ListPolicies(ctx context.Context, scope Scope, sceneKey string) ([]Policy, error)
	ListPolicyRevisions(ctx context.Context, scope Scope, policyID string, pageSize int, before int64) (RevisionPage, error)
	CreatePolicy(ctx context.Context, scope Scope, sceneKey, name, key string, refs ...resource.Reference) (Policy, bool, error)
	CreatePolicyWithSource(ctx context.Context, scope Scope, sceneKey, name, key string, source PolicySource, refs ...resource.Reference) (Policy, bool, error)
	SetPolicySource(ctx context.Context, scope Scope, policyID string, source PolicySource) (Policy, error)
	GetPolicyDraft(ctx context.Context, scope Scope, id string) (PolicyRevision, error)
	SavePolicyDraft(ctx context.Context, scope Scope, id, yaml string) (PolicyRevision, error)
	// CommitPolicyRevision rechecks the reviewed Draft under its write lock.
	CommitPolicyRevision(ctx context.Context, scope Scope, input PublicationInput) (PolicyRevision, bool, error)
	ActivatePolicyRevision(ctx context.Context, scope Scope, policyID, revisionID string, expected *string) (Policy, error)
	SetDefaultPolicy(ctx context.Context, scope Scope, sceneKey string, policyID, expected *string, mode ...string) (SceneModel, error)
	UpdateScene(ctx context.Context, scope Scope, sceneKey string, ttl *int64, plugins *resource.Plugins) (SceneModel, error)
	RenameScene(ctx context.Context, scope Scope, sceneKey, name string) (SceneModel, error)
	DeleteScene(ctx context.Context, scope Scope, sceneKey string) error
	DeactivatePolicyRevision(ctx context.Context, scope Scope, id, expected string) (Policy, error)
	SetPolicyArchived(ctx context.Context, scope Scope, id string, archived bool) (Policy, error)
	CommitSceneInitialization(ctx context.Context, scope Scope, input InitializationInput) (InitializedScene, bool, error)
}
