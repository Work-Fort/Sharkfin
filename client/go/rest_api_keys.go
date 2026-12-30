// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// APIKey is one of Sharkfin's own API keys. It never has the secret.
type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Principal  string     `json:"principal"`  // username the key signs in as
	KeyPrefix  string     `json:"key_prefix"` // start of the secret, to recognize it
	Scopes     []string   `json:"scopes"`     // policy groups the key adds
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"` // nil: never
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// CreatedAPIKey is a new key with its secret, which can't be read again.
type CreatedAPIKey struct {
	APIKey
	Key string `json:"key"`
}

// CreateAPIKeyRequest describes a new key. All fields but ExpiresAt are required.
type CreateAPIKeyRequest struct {
	Name      string     `json:"name"`
	Principal string     `json:"principal"`
	Scopes    []string   `json:"scopes"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"` // nil: never
}

// ListAPIKeys returns the API keys of principal, or everyone's when it is
// empty, also revoked and expired ones. Needs manage_roles.
func (c *RESTClient) ListAPIKeys(ctx context.Context, principal string) ([]APIKey, error) {
	path := "/api/v1/api-keys"
	if principal != "" {
		path += "?" + url.Values{"principal": {principal}}.Encode()
	}
	var out []APIKey
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateAPIKey creates an API key. Needs manage_roles; only super admins may
// give scopes other than "agent-build".
func (c *RESTClient) CreateAPIKey(ctx context.Context, req CreateAPIKeyRequest) (*CreatedAPIKey, error) {
	var out CreatedAPIKey
	if _, err := c.transport.do(ctx, http.MethodPost, "/api/v1/api-keys", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeAPIKey revokes an API key by ID and signs out whatever uses it. Returns
// an error wrapping ErrNotFound when there is no such key.
func (c *RESTClient) RevokeAPIKey(ctx context.Context, id string) error {
	_, err := c.transport.do(ctx, http.MethodDelete, "/api/v1/api-keys/"+url.PathEscape(id), nil, nil)
	return err
}
