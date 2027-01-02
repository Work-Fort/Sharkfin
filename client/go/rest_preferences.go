// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
)

const myPreferencesPath = "/api/v1/me/preferences"

// GetMyPreferences returns the caller's preferences, saved or default. They are
// the same on all their devices.
func (c *RESTClient) GetMyPreferences(ctx context.Context) (*UserPreferences, error) {
	var out UserPreferences
	if _, err := c.transport.do(ctx, http.MethodGet, myPreferencesPath, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateMyPreferences changes the preferences that are set in patch and returns
// all of them. The caller's connections get a user_preferences.updated event.
func (c *RESTClient) UpdateMyPreferences(ctx context.Context, patch UserPreferencesPatch) (*UserPreferences, error) {
	var out UserPreferences
	if _, err := c.transport.do(ctx, http.MethodPatch, myPreferencesPath, patch, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
