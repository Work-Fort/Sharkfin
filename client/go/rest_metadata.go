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
// keys model, requested_model, resolved_model, provider, account,
// profile_revision, harness, harness_version, runtime, adjutant_version,
// hold_target and label. account is Hive's name for the provider account in use (never an email
// address, key or token) and profile_revision the applied Hive profile
// revision, as a decimal string. hold_target is what Flow holds to pause the
// sender, agent:<id> or worker:<id>. None of the three is copied from the identity onto
// messages: send them in a message's own sender_metadata.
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
