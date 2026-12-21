// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
)

const myMetadataPath = "/api/v1/me/metadata"

// GetMyMetadata returns the caller's identity metadata (empty when unset).
func (c *RESTClient) GetMyMetadata(ctx context.Context) (map[string]any, error) {
	return c.myMetadata(ctx, http.MethodGet, nil)
}

// SetMyMetadata replaces the caller's identity metadata and returns the
// result. An empty or nil map clears it. The server accepts only the string
// keys model, requested_model, resolved_model, provider, harness,
// harness_version, runtime, adjutant_version and label.
func (c *RESTClient) SetMyMetadata(ctx context.Context, metadata map[string]any) (map[string]any, error) {
	if metadata == nil {
		metadata = map[string]any{}
	}
	return c.myMetadata(ctx, http.MethodPut, metadata)
}

// PatchMyMetadata merges patch into the caller's identity metadata and returns
// the result. A nil value removes its key.
func (c *RESTClient) PatchMyMetadata(ctx context.Context, patch map[string]any) (map[string]any, error) {
	if patch == nil {
		patch = map[string]any{}
	}
	return c.myMetadata(ctx, http.MethodPatch, patch)
}

func (c *RESTClient) myMetadata(ctx context.Context, method string, body any) (map[string]any, error) {
	var out struct {
		Metadata map[string]any `json:"metadata"`
	}
	if _, err := c.transport.do(ctx, method, myMetadataPath, body, &out); err != nil {
		return nil, err
	}
	return out.Metadata, nil
}
