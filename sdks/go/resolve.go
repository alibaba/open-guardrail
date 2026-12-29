package guardrail

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/alibaba/open-guardrail/sdks/go/openapi"
)

// ResolvePolicy reads the current binding or Scene default without creating a Run.
// The result is a preview, never an execution decision. Each call resolves the
// current inputs again, ignoring opts.IdempotencyKey.
func (c *Client) ResolvePolicy(ctx context.Context, req openapi.ResolvePolicyRequest, opts *RequestOptions) (*openapi.PolicyResolveResponse, error) {
	// The generated bool alone cannot distinguish a missing field from an
	// explicit enabled=false response for an unbound resource.
	var out struct {
		openapi.PolicyResolveResponse
		Enabled *bool `json:"enabled"`
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/runtime/v1alpha1/policies:resolve", nil, req, &out, requestMeta{csrf: true, retrySafe: true, opts: opts})
	if err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("open-guardrail: missing enabled in policy resolution")
	}
	out.PolicyResolveResponse.Enabled = *out.Enabled
	if err := validatePolicyResolution(&out.PolicyResolveResponse); err != nil {
		return nil, err
	}
	return &out.PolicyResolveResponse, nil
}

func validatePolicyResolution(out *openapi.PolicyResolveResponse) error {
	if !out.Enabled {
		if out.PolicyId != nil || out.PolicyRevisionId != nil || out.Enforcement != nil || out.Selection != nil {
			return fmt.Errorf("open-guardrail: inconsistent disabled policy resolution")
		}
		return nil
	}
	if out.PolicyId == nil || strings.TrimSpace(*out.PolicyId) == "" ||
		out.PolicyRevisionId == nil || strings.TrimSpace(*out.PolicyRevisionId) == "" {
		return fmt.Errorf("open-guardrail: missing policy or revision ID in enabled policy resolution")
	}
	if out.Enforcement != nil && !out.Enforcement.Valid() {
		return fmt.Errorf("open-guardrail: unknown policy enforcement")
	}
	// A Scene default has no selection. A supplied selection must identify its source.
	if sel := out.Selection; sel != nil {
		if !sel.Source.Valid() || (sel.RevisionMode != nil && !sel.RevisionMode.Valid()) ||
			(sel.RevisionStatus != nil && !sel.RevisionStatus.Valid()) {
			return fmt.Errorf("open-guardrail: invalid policy selection")
		}
	}
	return nil
}
