package spec

import (
	"encoding/json"
	"errors"

	"github.com/alibaba/open-guardrail/extension/resource"
)

var ErrSceneAlreadyInitialized = errors.New("scene already initialized")

type SceneModel struct {
	CreatedBy          *string           `json:"createdBy"`
	CreatedAt          *int64            `json:"createdAt"`
	UpdatedBy          *string           `json:"updatedBy"`
	UpdatedAt          *int64            `json:"updatedAt"`
	Plugins            *resource.Plugins `json:"plugins,omitempty"`
	Key                string            `json:"key"`
	SceneAdmin         bool              `json:"sceneAdmin,omitempty"`
	Name               string            `json:"name"`
	DefaultEnforcement string            `json:"defaultEnforcement,omitempty"`
	DefaultPolicyID    *string           `json:"defaultPolicyId,omitempty"`
	RunTTLSeconds      int64             `json:"runTtlSeconds"`
}
type Policy struct {
	ID               string   `json:"id"`
	SceneKey         string   `json:"sceneKey"`
	Name             string   `json:"name"`
	SourceKey        *string  `json:"sourceKey,omitempty"`
	SourceJSON       *string  `json:"sourceJson,omitempty"`
	LifecycleState   string   `json:"lifecycleState"`
	ActiveRevisionID *string  `json:"activeRevisionId,omitempty"`
	Maintainers      []string `json:"maintainers"`
}

// PolicySource is caller-supplied opaque data. It has no selection semantics.
type PolicySource struct {
	Key  *string
	JSON *string
}

func (s PolicySource) Valid() bool {
	return (s.Key == nil || len([]rune(*s.Key)) <= 64) &&
		(s.JSON == nil || len([]rune(*s.JSON)) <= 1024)
}

type PolicyRevision struct {
	ID             string          `json:"id"`
	PolicyID       string          `json:"policyId"`
	Status         string          `json:"status"`
	RevisionNumber *int64          `json:"revisionNumber,omitempty"`
	YAML           string          `json:"yaml"`
	Metadata       json.RawMessage `json:"metadata,omitempty"`
	Digest         *string         `json:"digest,omitempty"`
	UpdatedBy      string          `json:"updatedBy"`
	UpdatedAt      int64           `json:"updatedAt"`
	PublishedAt    *int64          `json:"publishedAt,omitempty"`
	PublishedBy    *string         `json:"publishedBy,omitempty"`
}
type InitializedScene struct {
	Scene    SceneModel     `json:"scene"`
	Policy   Policy         `json:"policy"`
	Revision PolicyRevision `json:"revision"`
}

// RevisionSummary lists published versions without YAML.
type RevisionSummary struct {
	ID             string `json:"id"`
	PolicyID       string `json:"policyId"`
	RevisionNumber int64  `json:"revisionNumber"`
	Digest         string `json:"digest"`
	PublishedAt    int64  `json:"publishedAt"`
	PublishedBy    string `json:"publishedBy"`
}
type RevisionPage struct {
	Items      []RevisionSummary `json:"items"`
	NextBefore *int64            `json:"nextBefore,omitempty"`
}
