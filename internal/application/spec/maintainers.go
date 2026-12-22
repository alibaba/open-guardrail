package spec

import (
	"context"
	"regexp"
	"slices"
)

const MaxMaintainers = 100

var maintainerID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]{0,127}$`)

func ValidActorID(id string) bool {
	return maintainerID.MatchString(id)
}

func ValidMaintainers(ids []string) bool {
	if len(ids) == 0 || len(ids) > MaxMaintainers {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !ValidActorID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (p Policy) CanMaintain(actor string) bool {
	return actor != "" && slices.Contains(p.Maintainers, actor)
}

// The repository checks the current list while holding the Policy write lock.
func (s *Service) SetPolicyMaintainers(ctx context.Context, scope Scope, id string, maintainers []string) (Policy, error) {
	return s.ReplacePolicyMaintainers(ctx, scope, id, maintainers, nil)
}

func (s *Service) ReplacePolicyMaintainers(ctx context.Context, scope Scope, id string, maintainers, expected []string) (Policy, error) {
	if !ValidMaintainers(maintainers) {
		return Policy{}, ErrInvalid
	}
	maintainers = slices.Clone(maintainers)
	slices.Sort(maintainers)
	return s.repository.ReplacePolicyMaintainers(ctx, scope, id, maintainers, expected)
}

func (s *Service) CanAdmin(ctx context.Context, scope Scope, chain []Target) (bool, error) {
	if scope.Unrestricted {
		return true, nil
	}
	return s.repository.CanAdmin(ctx, scope.ActorID, chain)
}

func (s *Service) ListResourceAdmins(ctx context.Context, target Target) ([]string, error) {
	return s.repository.ListResourceAdmins(ctx, target)
}

func (s *Service) ListAdminResources(ctx context.Context, actorID string, resourceType ResourceType) ([]string, error) {
	return s.repository.ListAdminResources(ctx, actorID, resourceType)
}

func (s *Service) SetResourceAdmins(ctx context.Context, scope Scope, target Target, actors []string) ([]string, error) {
	return s.ReplaceResourceAdmins(ctx, scope, target, actors, nil)
}

// A non-nil expected list is the exact ordered list returned by the previous read.
func (s *Service) ReplaceResourceAdmins(ctx context.Context, scope Scope, target Target, actors, expected []string) ([]string, error) {
	return s.repository.ReplaceResourceAdmins(ctx, scope, target, actors, expected)
}
