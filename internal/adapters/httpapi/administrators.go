package httpapi

import (
	"net/http"
	"slices"

	contract "github.com/alibaba/open-guardrail/api/openapi"
	"github.com/alibaba/open-guardrail/internal/application/spec"
)

// Keep request-specific decisions out of persisted models and idempotency records.
type sceneView struct {
	spec.SceneModel
	CanManage bool `json:"canManage"`
	Inherited bool `json:"inherited"`
}

type policyView struct {
	spec.Policy
	CanManage bool `json:"canManage"`
	Inherited bool `json:"inherited"`
}

func (s *server) sceneViews(r *http.Request, scope spec.Scope, scenes []spec.SceneModel) ([]sceneView, error) {
	ctx := r.Context()
	parent, err := s.options.ModelSpecs.CanAdmin(ctx, scope, spec.SceneChain(scope, "")[:3])
	if err != nil {
		return nil, err
	}
	out := make([]sceneView, 0, len(scenes))
	for _, scene := range scenes {
		// Reads already load direct grants in storage. Mutation results can be
		// replayed from an idempotency record, so refresh the caller's grant.
		if r.Method != http.MethodGet && !scope.Unrestricted {
			scene.SceneAdmin, err = s.options.ModelSpecs.CanAdmin(ctx, scope, spec.SceneChain(scope, scene.Key)[3:])
			if err != nil {
				return nil, err
			}
		}
		out = append(out, sceneView{scene, parent || scene.SceneAdmin, parent && !scene.SceneAdmin && !scope.Unrestricted})
	}
	return out, nil
}

func (s *server) writeScene(w http.ResponseWriter, r *http.Request, scope spec.Scope, scene spec.SceneModel) {
	out, err := s.sceneViews(r, scope, []spec.SceneModel{scene})
	if err != nil {
		s.modelSpecError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

func (s *server) writePolicies(w http.ResponseWriter, r *http.Request, scope spec.Scope, status int, policies []spec.Policy, single bool) {
	out := make([]policyView, 0, len(policies))
	parents := make(map[string]bool)
	for _, p := range policies {
		parent, ok := parents[p.SceneKey]
		if !ok {
			allowed, err := s.options.ModelSpecs.CanAdmin(r.Context(), scope, spec.SceneChain(scope, p.SceneKey))
			if err != nil {
				s.modelSpecError(w, r, err)
				return
			}
			parent = allowed
			parents[p.SceneKey] = parent
		}
		own := p.CanMaintain(scope.ActorID)
		out = append(out, policyView{p, parent || own, parent && !own && !scope.Unrestricted})
	}
	if single {
		writeJSON(w, status, out[0])
		return
	}
	writeJSON(w, status, out)
}

type administrators struct {
	Maintainers []string `json:"maintainers"`
}

func (s *server) GetResourceAdmins(w http.ResponseWriter, r *http.Request, level string) {
	s.resourceAdmins(w, r, level, "")
}

func (s *server) SetResourceAdmins(w http.ResponseWriter, r *http.Request, level string, _ contract.SetResourceAdminsParams) {
	s.resourceAdmins(w, r, level, "")
}

func (s *server) GetSceneMaintainers(w http.ResponseWriter, r *http.Request, key string) {
	s.resourceAdmins(w, r, "scene", key)
}

func (s *server) SetSceneMaintainers(w http.ResponseWriter, r *http.Request, key string, _ contract.SetSceneMaintainersParams) {
	s.resourceAdmins(w, r, "scene", key)
}

func (s *server) resourceAdmins(w http.ResponseWriter, r *http.Request, level, key string) {
	scope, ok := s.specScope(w, r)
	if !ok {
		return
	}
	chain := spec.SceneChain(scope, key)
	switch level {
	case "workspace":
		chain = chain[:2]
	case "project":
		chain = chain[:3]
	case "platform":
		chain = chain[:1]
	default:
		if level != "scene" || !modelSceneKey.MatchString(key) {
			s.modelSpecError(w, r, spec.ErrInvalid)
			return
		}
		if _, err := s.options.ModelSpecs.GetSceneModel(r.Context(), scope, key); err != nil {
			s.modelSpecError(w, r, err)
			return
		}
	}
	target := chain[len(chain)-1]
	models := s.options.ModelSpecs
	var ids []string
	var err error
	if r.Method == http.MethodPut {
		var in struct {
			Maintainers         []string `json:"maintainers"`
			ExpectedMaintainers []string `json:"expectedMaintainers"`
		}
		if !s.decodeModel(w, r, &in, 1<<20) {
			return
		}
		if !scope.Unrestricted && slices.ContainsFunc(in.Maintainers, func(id string) bool {
			return !operatorIdentifier.MatchString(id)
		}) {
			s.modelSpecError(w, r, spec.ErrInvalid)
			return
		}
		ids, err = models.ReplaceResourceAdmins(r.Context(), scope, target, in.Maintainers, in.ExpectedMaintainers)
	} else {
		var allowed bool
		allowed, err = models.CanAdmin(r.Context(), scope, chain)
		if err == nil && !allowed {
			err = spec.ErrForbidden
		}
		if err == nil {
			ids, err = models.ListResourceAdmins(r.Context(), target)
		}
	}
	if err != nil {
		s.modelSpecError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, administrators{ids})
}
