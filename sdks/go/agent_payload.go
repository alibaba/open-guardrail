package guardrail

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/alibaba/open-guardrail/sdks/go/openapi"
)

// AgentPayload is a self-contained, JSON-serializable Guardrail handoff object
// that an integrating gateway or platform can embed directly inside its own
// business response envelope for an evaluating Agent.
type AgentPayload struct {
	GuardrailRunID string                  `json:"guardrailRunId"`
	Lifecycle      openapi.PolicyRunStatus `json:"lifecycle"`
	SceneKey       string                  `json:"sceneKey,omitempty"`
	BusinessID     string                  `json:"businessId,omitempty"`
	DeadlineAt     int64                   `json:"deadlineAt,omitempty"`
	ChangeSet      json.RawMessage         `json:"changeSet,omitempty"`
	PolicyYAML     string                  `json:"policyYaml,omitempty"`
	PolicyRevision *AgentPolicyRevision    `json:"policyRevision,omitempty"`
	Submission     *AgentSubmissionTarget  `json:"submission,omitempty"`
	Result         *AgentPayloadResult     `json:"result,omitempty"`
}

// AgentPolicyRevision identifies the frozen policy revision bound to a Run.
type AgentPolicyRevision struct {
	ID       string `json:"id"`
	PolicyID string `json:"policyId,omitempty"`
}

// AgentSubmissionTarget carries the resolved submission endpoint and optional
// Run-scoped credential for an OPEN Run.
// BearerToken is a Run-scoped secret; do not log it or expose it to untrusted clients.
type AgentSubmissionTarget struct {
	URL              string `json:"url"`
	BearerToken      string `json:"bearerToken,omitempty"`
	ExpiresAt        int64  `json:"expiresAt,omitempty"`
	BaseSubmissionNo int64  `json:"baseSubmissionNo"`
}

// AgentPayloadResult summarizes a terminal assessment outcome (ALLOW or DENY).
type AgentPayloadResult struct {
	Outcome     openapi.ActionCheckOutcome `json:"outcome"`
	Verdict     openapi.RunResult          `json:"verdict,omitempty"`
	Decision    openapi.Decision           `json:"decision,omitempty"`
	Enforcement openapi.Enforcement        `json:"enforcement,omitempty"`
	Summary     string                     `json:"summary,omitempty"`
	Checks      []openapi.SnapshotCheck    `json:"checks,omitempty"`
	ExpiresAt   int64                      `json:"expiresAt,omitempty"`
}

type agentPayloadConfig struct {
	overrideToken     string
	overrideExpiresAt int64
	hasTokenOverride  bool
}

// AgentPayloadOption customizes Client.BuildAgentPayload.
type AgentPayloadOption func(*agentPayloadConfig)

// WithSubmissionToken supplies a cached or freshly rotated submission token
// when CheckAction replayed an existing OPEN Run (where CheckAction omits
// SubmissionCredential).
func WithSubmissionToken(token string, expiresAt int64) AgentPayloadOption {
	return func(cfg *agentPayloadConfig) {
		cfg.overrideToken = strings.TrimSpace(token)
		cfg.overrideExpiresAt = expiresAt
		cfg.hasTokenOverride = true
	}
}

// BuildAgentPayload packages an ActionCheckResult into a standard AgentPayload
// ready to be embedded in the caller's own response envelope.
//
// For NEED_EVIDENCE, it validates that res.SubmissionUrl is a same-origin
// relative path and resolves it against the Client's trusted baseURL (appending
// projectId when configured on the Client and not already present).
// For terminal outcomes (ALLOW / DENY), Submission is omitted and Result is
// populated instead. NOT_ENABLED returns an error because no Run exists.
func (c *Client) BuildAgentPayload(res *ActionCheckResult, opts ...AgentPayloadOption) (*AgentPayload, error) {
	if c == nil || c.baseURL == "" {
		return nil, fmt.Errorf("open-guardrail: client is not initialized")
	}
	if res == nil {
		return nil, fmt.Errorf("open-guardrail: action check result is nil")
	}
	if res.IsNotEnabled() {
		return nil, fmt.Errorf("open-guardrail: cannot build agent payload for NOT_ENABLED outcome")
	}
	if res.Run == nil || res.Run.Id == "" {
		return nil, fmt.Errorf("open-guardrail: action check result is missing run identity")
	}

	var cfg agentPayloadConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	run := res.Run
	payload := &AgentPayload{
		GuardrailRunID: run.Id,
		Lifecycle:      run.Status,
		SceneKey:       run.SceneKey,
		DeadlineAt:     run.DeadlineAt,
	}
	if run.BusinessId != nil {
		payload.BusinessID = *run.BusinessId
	}
	if len(run.ChangeSet) > 0 {
		payload.ChangeSet = append(json.RawMessage(nil), run.ChangeSet...)
	}
	if res.PolicyRevision != nil {
		payload.PolicyYAML = res.PolicyRevision.Yaml
		payload.PolicyRevision = &AgentPolicyRevision{
			ID:       res.PolicyRevision.Id,
			PolicyID: res.PolicyRevision.PolicyId,
		}
	}

	if res.NeedsEvidence() {
		if res.SubmissionUrl == nil || strings.TrimSpace(*res.SubmissionUrl) == "" {
			return nil, fmt.Errorf("open-guardrail: NEED_EVIDENCE result is missing submissionUrl")
		}
		resolvedURL, err := c.resolveSubmissionURL(*res.SubmissionUrl)
		if err != nil {
			return nil, err
		}
		target := &AgentSubmissionTarget{
			URL:              resolvedURL,
			BaseSubmissionNo: run.LatestSubmissionNo,
		}
		if cfg.hasTokenOverride {
			if cfg.overrideToken == "" {
				return nil, fmt.Errorf("open-guardrail: submission token override must not be empty")
			}
			if cfg.overrideExpiresAt <= 0 || (run.DeadlineAt > 0 && cfg.overrideExpiresAt > run.DeadlineAt) {
				return nil, fmt.Errorf("open-guardrail: submission token expiry must be positive and within run deadline")
			}
			target.BearerToken = cfg.overrideToken
			target.ExpiresAt = cfg.overrideExpiresAt
		} else if res.HasCredential() {
			target.BearerToken = res.SubmissionCredential.Token
			target.ExpiresAt = res.SubmissionCredential.ExpiresAt
		}
		payload.Submission = target
		return payload, nil
	}

	switch res.Outcome {
	case openapi.ActionCheckAllow, openapi.ActionCheckDeny:
	default:
		return nil, fmt.Errorf("open-guardrail: unknown action outcome %q", res.Outcome)
	}

	result := &AgentPayloadResult{
		Outcome:     res.Outcome,
		Enforcement: res.EffectiveEnforcement(),
	}
	if run.Result != nil {
		result.Verdict = *run.Result
	}
	if run.Decision != nil {
		result.Decision = *run.Decision
	}
	if run.DecisionExpiresAt != nil {
		result.ExpiresAt = *run.DecisionExpiresAt
	}
	if res.FinalSubmission != nil {
		result.Verdict = res.FinalSubmission.Verdict
		result.Summary = res.FinalSubmission.Summary
		if len(res.FinalSubmission.Snapshot.Checks) > 0 {
			result.Checks = append([]openapi.SnapshotCheck(nil), res.FinalSubmission.Snapshot.Checks...)
		}
	}
	payload.Result = result
	return payload, nil
}

func (c *Client) resolveSubmissionURL(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "\\") {
		return "", fmt.Errorf("open-guardrail: submissionUrl must be a same-origin relative path")
	}
	rel, err := url.Parse(trimmed)
	if err != nil || rel.Scheme != "" || rel.Host != "" || rel.User != nil || rel.Opaque != "" || rel.Fragment != "" {
		return "", fmt.Errorf("open-guardrail: submissionUrl must be a same-origin relative path")
	}
	for _, seg := range strings.Split(rel.Path, "/") {
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("open-guardrail: submissionUrl must not contain dot segments")
		}
	}
	if c.projectID != "" {
		q := rel.Query()
		if !q.Has("projectId") {
			q.Set("projectId", c.projectID)
			rel.RawQuery = q.Encode()
		}
	}
	return c.baseURL + rel.String(), nil
}
