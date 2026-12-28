package guardrail

import (
	"context"
	"fmt"
	"net/http"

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
	return &out.PolicyResolveResponse, nil
}
