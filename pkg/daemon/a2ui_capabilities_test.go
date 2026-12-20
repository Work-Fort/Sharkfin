// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
)

func TestA2UICapabilities_RESTAndMCPMatchTheOfficialSchema(t *testing.T) {
	c := newUpdFx(t)
	rest := NewRESTHandler(c.store, c.hub, nil)
	c.mux.HandleFunc("GET /api/v1/a2ui/capabilities", rest.handleA2UICapabilities)
	rec := c.doReq(c.bob, http.MethodGet, "/api/v1/a2ui/capabilities", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, a2uicard.ValidateCapabilities(rec.Body.Bytes()), rec.Body.String())
	require.Contains(t, rec.Body.String(), a2uicard.BasicCatalogID)
	require.NotContains(t, rec.Body.String(), "inlineCatalogs")

	mcpSrv := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	ctx := context.WithValue(t.Context(), usernameKey, c.bob.Username)
	res, err := mcpSrv.handleA2UICapabilities(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	require.False(t, res.IsError)
	text := res.Content[0].(mcp.TextContent).Text
	require.NoError(t, a2uicard.ValidateCapabilities([]byte(text)), text)

}
