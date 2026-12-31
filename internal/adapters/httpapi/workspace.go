package httpapi

import (
	"net/http"
	"strings"

	"github.com/alibaba/open-guardrail/internal/application/spec"
	"github.com/alibaba/open-guardrail/internal/application/workspace"
)

func (s *server) ListWorkspaces(w http.ResponseWriter, r *http.Request) {
	if !s.guard(w, r) {
		return
	}
	if s.options.Workspaces == nil {
		writeError(w, r, http.StatusNotFound, "WORKSPACES_NOT_CONFIGURED", "Workspaces are not configured")
		return
	}
	operator, ok := s.trustedOperator(w, r)
	if !ok {
		return
	}
	spaces, err := s.options.Workspaces.Workspaces(r.Context())
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "WORKSPACES_UNAVAILABLE", "Workspace directory unavailable")
		return
	}
	type project struct {
		workspace.Project
		CanManageScenes bool `json:"canManageScenes"`
	}
	type entry struct {
		Projects []project `json:"projects"`
		workspace.Entry
		CanManage     bool `json:"canManage"`
		PlatformAdmin bool `json:"platformAdmin"`
	}
	grants := make(map[string]bool)
	managed := make(map[string]bool)
	platform := false
	if models := s.options.ModelSpecs; models != nil && s.options.TrustedOperatorNamespace != "" {
		ids, err := models.ListAdminResources(r.Context(), operator, spec.ResourceWorkspace)
		if err != nil {
			s.modelSpecError(w, r, err)
			return
		}
		for _, id := range ids {
			grants[id] = true
		}
		for _, kind := range []spec.ResourceType{spec.ResourceProject, spec.ResourceScene} {
			resources, err := models.ListAdminResources(r.Context(), operator, kind)
			if err != nil {
				s.modelSpecError(w, r, err)
				return
			}
			for _, resource := range resources {
				id, _, _ := strings.Cut(resource, ":")
				managed[id] = true
			}
		}
		platform, err = models.CanAdmin(r.Context(), spec.Scope{ActorID: operator}, []spec.Target{{ResourceType: spec.ResourcePlatform, ResourceID: "platform"}})
		if err != nil {
			s.modelSpecError(w, r, err)
			return
		}
	}
	out := make([]entry, 0, len(spaces))
	for _, space := range spaces {
		admin := platform || grants[space.ID]
		projects := make([]project, 0, len(space.Projects))
		for _, p := range space.Projects {
			projects = append(projects, project{p, admin || managed[p.ID]})
		}
		out = append(out, entry{Projects: projects, Entry: space, CanManage: admin, PlatformAdmin: platform})
	}
	writeJSON(w, http.StatusOK, out)
}
