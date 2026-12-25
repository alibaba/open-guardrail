package run

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/alibaba/open-guardrail/extension/resource"
	"github.com/alibaba/open-guardrail/internal/application/spec"
	rundomain "github.com/alibaba/open-guardrail/internal/domain/run"
)

func normalizeResourceGroups(resources []resource.Reference) ([][]resource.Reference, []resource.Reference, error) {
	if len(resources) == 0 {
		return [][]resource.Reference{}, nil, nil
	}
	refs := slices.Clone(resources)
	slices.SortFunc(refs, func(a, b resource.Reference) int {
		if n := cmp.Compare(a.Kind, b.Kind); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	groups := [][]resource.Reference{refs}
	if !(resource.Resolution{Groups: groups}).Valid() {
		return nil, nil, ErrInvalid
	}
	return groups, refs, nil
}

type CheckActionInput struct {
	SceneKey   string                  `json:"sceneKey"`
	BusinessID string                  `json:"businessId"`
	Resources  []resource.Reference    `json:"resources,omitempty"`
	ChangeSet  json.RawMessage         `json:"changeSet,omitempty"`
	References []resource.RunReference `json:"references,omitempty"`
}

type ResolvePolicyInput struct {
	SceneKey  string               `json:"sceneKey"`
	Resources []resource.Reference `json:"resources,omitempty"`
	ChangeSet json.RawMessage      `json:"changeSet,omitempty"`
}

type ResolvePolicyResult struct {
	Enabled          bool       `json:"enabled"`
	Enforcement      string     `json:"enforcement,omitempty"`
	PolicyID         string     `json:"policyId,omitempty"`
	PolicyRevisionID string     `json:"policyRevisionId,omitempty"`
	Selection        *Selection `json:"selection,omitempty"`
}

type PolicySelectionResolveInput struct {
	SceneKey       string
	ResourceGroups [][]resource.Reference
}

type ActionSubmissionCredential struct {
	RunID     string `json:"runId"`
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expiresAt"`
}

type CheckActionResult struct {
	Reasons              []string                    `json:"reasons,omitempty"`
	Outcome              string                      `json:"outcome"`
	Replayed             bool                        `json:"replayed"`
	Enforcement          string                      `json:"enforcement,omitempty"`
	Run                  *PolicyRun                  `json:"run,omitempty"`
	PolicyRevision       *spec.PolicyRevision        `json:"policyRevision,omitempty"`
	FinalSubmission      *StoredSubmission           `json:"finalSubmission,omitempty"`
	SubmissionURL        string                      `json:"submissionUrl,omitempty"`
	SubmissionCredential *ActionSubmissionCredential `json:"submissionCredential,omitempty"`
}

// CheckAction checks current inputs rather than replaying a historical HTTP
// response. It does not grant base resource authorization or execute the action.
func (s *Service) CheckAction(ctx context.Context, scope Scope, input CheckActionInput) (CheckActionResult, error) {
	if scope.SubmissionCredentialHash != "" {
		return CheckActionResult{}, ErrUnauthorized
	}
	if scope.ActorID == "" || scope.WorkspaceID == "" || scope.ProjectID == "" || !ValidBusinessID(input.BusinessID) || input.SceneKey == "" {
		return CheckActionResult{}, ErrInvalid
	}
	if len(input.ChangeSet) == 0 {
		input.ChangeSet = json.RawMessage(`{}`)
	}
	if s.scenePlugins == nil {
		return CheckActionResult{}, ErrUnavailable
	}
	result, err := s.create(ctx, scope, CreateInput{
		SceneKey: input.SceneKey, BusinessID: input.BusinessID, Resources: input.Resources,
		References: input.References, ChangeSet: input.ChangeSet,
	}, true)
	if errors.Is(err, ErrActionNotEnabled) {
		return CheckActionResult{Outcome: "NOT_ENABLED", Reasons: []string{"No matching policy binding or Scene default policy"}}, nil
	}
	if errors.Is(err, ErrNotFound) {
		return CheckActionResult{}, ErrSceneNotFound
	}
	if err != nil {
		return CheckActionResult{}, err
	}
	if result.enforcement == "" {
		result.enforcement = spec.EnforcementEnforce
	}
	return s.actionResult(ctx, scope, result)
}

// ResolvePolicy performs a read-only effective policy resolution without locking
// the Scene, creating a Run, issuing credentials, or writing audit records.
func (s *Service) ResolvePolicy(ctx context.Context, scope Scope, input ResolvePolicyInput) (ResolvePolicyResult, error) {
	if scope.SubmissionCredentialHash != "" {
		return ResolvePolicyResult{}, ErrUnauthorized
	}
	if scope.ActorID == "" || scope.WorkspaceID == "" || scope.ProjectID == "" || input.SceneKey == "" {
		return ResolvePolicyResult{}, ErrInvalid
	}
	if len(input.ChangeSet) == 0 {
		input.ChangeSet = json.RawMessage(`{}`)
	}
	canonical, digest, err := rundomain.Canonicalize(input.ChangeSet)
	if err != nil {
		return ResolvePolicyResult{}, ErrInvalid
	}
	groups, sortedResources, err := normalizeResourceGroups(input.Resources)
	if err != nil {
		return ResolvePolicyResult{}, err
	}
	if s.scenePlugins == nil {
		return ResolvePolicyResult{}, ErrUnavailable
	}
	plugins, err := s.scenePlugins(ctx, scope, input.SceneKey)
	if errors.Is(err, ErrNotFound) {
		return ResolvePolicyResult{}, ErrSceneNotFound
	}
	if err != nil {
		return ResolvePolicyResult{}, err
	}
	_, _, groups, err = applyScenePlugins(ctx, plugins, input.SceneKey, "", sortedResources, canonical, digest, groups, pluginOptions{
		includeActionContext: true,
		resolveResources:     true,
		readOnly:             true,
	})
	if err != nil {
		return ResolvePolicyResult{}, err
	}
	out, err := s.repository.ResolvePolicySelection(ctx, scope, PolicySelectionResolveInput{
		SceneKey:       input.SceneKey,
		ResourceGroups: groups,
	})
	if errors.Is(err, ErrActionNotEnabled) {
		return ResolvePolicyResult{Enabled: false}, nil
	}
	if errors.Is(err, ErrNotFound) {
		return ResolvePolicyResult{}, ErrSceneNotFound
	}
	if err != nil {
		return ResolvePolicyResult{}, err
	}
	if out.Enabled && out.Enforcement == "" {
		out.Enforcement = spec.EnforcementEnforce
	}
	return out, nil
}

type pluginOptions struct {
	includeActionContext bool
	resolveResources     bool
	readOnly             bool
}

func applyScenePlugins(ctx context.Context, plugins ScenePlugins, sceneKey, businessID string, resources []resource.Reference, canonical []byte, digest string, groups [][]resource.Reference, opts pluginOptions) ([]byte, string, [][]resource.Reference, error) {
	if plugins.Enricher != nil {
		request := resource.ChangeSetRequest{SceneKey: sceneKey, ChangeSet: canonical, ReadOnly: opts.readOnly}
		if opts.includeActionContext {
			request.BusinessID, request.Resources = businessID, resources
		}
		enriched, err := plugins.Enricher.EnrichChangeSet(ctx, request)
		if errors.Is(err, resource.ErrInvalid) {
			return nil, "", nil, ErrInvalid
		}
		if err != nil {
			return nil, "", nil, resource.ErrUnavailable
		}
		canonical, digest, err = rundomain.Canonicalize(enriched)
		if err != nil {
			return nil, "", nil, resource.ErrUnavailable
		}
	}
	if plugins.Resolver != nil && opts.resolveResources {
		resolved, err := plugins.Resolver.ResolveResources(ctx, resource.ResolveRequest{
			SceneKey:  sceneKey,
			ChangeSet: canonical,
		})
		if errors.Is(err, resource.ErrInvalid) {
			return nil, "", nil, ErrInvalid
		}
		if err != nil || !resolved.Valid() {
			return nil, "", nil, resource.ErrUnavailable
		}
		groups = resolved.Groups
	}
	return canonical, digest, groups, nil
}

func (run PolicyRun) ActionValid(now int64) bool {
	return (run.Status == "OPEN" && run.DeadlineAt > now) ||
		(run.Status == "FINISHED" && run.DecisionExpiresAt != nil && *run.DecisionExpiresAt > now)
}

func (s *Service) actionResult(ctx context.Context, scope Scope, result createResult) (CheckActionResult, error) {
	run := result.run
	out := CheckActionResult{Outcome: "DENY", Replayed: !result.created, Enforcement: result.enforcement, Run: &run}

	if run.Status == "OPEN" {
		revision, err := s.repository.GetRunPolicyRevision(ctx, scope, run.ID)
		if err != nil {
			return CheckActionResult{}, err
		}
		if revision.ID != run.PolicyRevisionID || revision.PolicyID != run.PolicyID || revision.Status != "PUBLISHED" {
			return CheckActionResult{}, ErrUnavailable
		}

		out.Outcome = "NEED_EVIDENCE"
		out.PolicyRevision = &revision
		if result.token != "" {
			out.SubmissionCredential = &ActionSubmissionCredential{RunID: run.ID, Token: result.token, ExpiresAt: run.DeadlineAt}
		}
	} else if run.Status == "FINISHED" {
		if run.FinalSubmissionID == nil {
			return CheckActionResult{}, ErrUnavailable
		}

		if run.Result != nil && *run.Result == "PASS" && run.Decision != nil && *run.Decision == "ALLOW" {
			out.Outcome = "ALLOW"
		} else {
			final, err := s.repository.GetRunSubmission(ctx, scope, run.ID, *run.FinalSubmissionID)
			if err != nil {
				return CheckActionResult{}, err
			}
			if final.ID != *run.FinalSubmissionID || final.RunID != run.ID {
				return CheckActionResult{}, ErrUnavailable
			}
			out.FinalSubmission = &final
		}
	}
	// Reads above may consume the remainder of a short validity window.
	if !run.ActionValid(s.now().Unix()) {
		return CheckActionResult{}, ErrExpired
	}
	return out, nil
}
