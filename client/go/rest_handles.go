// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// DeleteHandle deletes an exclusive role handle (optional leading @) that nobody
// holds. Only admins may. Returns an error wrapping ErrNotFound when there is no
// such handle, and ErrConflict when it is held, is a broadcast mention group, or
// belongs to a Hive team or project.
func (c *RESTClient) DeleteHandle(ctx context.Context, slug string) error {
	slug = strings.TrimPrefix(strings.TrimSpace(slug), "@")
	_, err := c.transport.do(ctx, http.MethodDelete, "/api/v1/handles/"+url.PathEscape(slug), nil, nil)
	return err
}
