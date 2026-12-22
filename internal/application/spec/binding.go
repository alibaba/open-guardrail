package spec

import (
	"context"

	"github.com/alibaba/open-guardrail/extension/resource"
)

const (
	EnforcementEnforce = "ENFORCE"
	EnforcementAudit   = "AUDIT"
)

func ValidEnforcement(value string) bool {
	return value == EnforcementEnforce || value == EnforcementAudit
}

func NormalizeEnforcement(value string) (string, bool) {
	if value == "" {
		return EnforcementAudit, true
	}
	if !ValidEnforcement(value) {
		return "", false
	}
	return value, true
}

type Binding struct {
	Resource         resource.Reference `json:"resource"`
	PolicyID         string             `json:"policyId"`
	PolicyRevisionID *string            `json:"policyRevisionId,omitempty"`
	Enforcement      string             `json:"enforcement,omitempty"`
}

type BindingPage struct {
	Items     []Binding           `json:"items"`
	NextAfter *resource.Reference `json:"nextAfter,omitempty"`
}

type BindingWriteOptions struct {
	CreateOnly bool
	AllowDraft bool
}

func (s *Service) PutBinding(ctx context.Context, scope Scope, scene string, binding Binding) (Binding, error) {
	return s.PutBindingWithOptions(ctx, scope, scene, binding, BindingWriteOptions{})
}

func (s *Service) PutBindingWithOptions(ctx context.Context, scope Scope, scene string, binding Binding, options BindingWriteOptions) (Binding, error) {
	if !binding.Resource.Valid() || binding.PolicyID == "" || (binding.PolicyRevisionID != nil && *binding.PolicyRevisionID == "") {
		return Binding{}, ErrInvalid
	}
	if binding.Enforcement != "" && !ValidEnforcement(binding.Enforcement) {
		return Binding{}, ErrInvalid
	}
	return s.repository.PutBindingWithOptions(ctx, scope, scene, binding, options)
}

func (s *Service) DeleteBinding(ctx context.Context, scope Scope, scene string, ref resource.Reference) error {
	if !ref.Valid() {
		return ErrInvalid
	}
	return s.repository.DeleteBinding(ctx, scope, scene, ref)
}

func (s *Service) ListBindings(ctx context.Context, scope Scope, scene string, limit int, after *resource.Reference) (BindingPage, error) {
	if limit < 1 || limit > 100 || (after != nil && !after.Valid()) {
		return BindingPage{}, ErrInvalid
	}
	return s.repository.ListBindings(ctx, scope, scene, limit, after)
}
