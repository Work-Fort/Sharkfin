// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
)

// handleA2UICapabilities answers GET /api/v1/a2ui/capabilities with the
// renderer capabilities object of the A2UI v1.0 spec (renderer_capabilities.json):
// the basic catalog only, no inline catalogs. Agents do not announce theirs:
// the server checks every card when it is sent.
func (h *RESTHandler) handleA2UICapabilities(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity == nil {
		return
	}
	writeJSON(w, http.StatusOK, a2uicard.Capabilities())
}

func newA2UICapabilitiesTool() mcp.Tool {
	return mcp.NewTool("a2ui_capabilities",
		mcp.WithDescription("The A2UI renderer capabilities of this server, in the spec's shape (renderer_capabilities.json): version 1.0, the basic catalog, no inline catalogs. Agents do not announce theirs: every card is checked when it is sent. A2UI 1.0 with the basic catalog; agent functions and custom catalogs are not supported."),
	)
}

func (s *SharkfinMCP) handleA2UICapabilities(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	data, _ := json.Marshal(a2uicard.Capabilities())
	return mcp.NewToolResultText(string(data)), nil
}
