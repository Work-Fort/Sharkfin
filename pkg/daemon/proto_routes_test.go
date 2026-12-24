// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// protoCall is a REST endpoint with Proto types. A nil type means that
// the direction has no JSON body.
type protoCall struct {
	request  proto.Message
	response proto.Message
}

// serviceCalls are the endpoints other services call, and the client endpoints
// Proto covers, with their Proto types.
var serviceCalls = map[string]protoCall{
	"POST /api/v1/auth/session":                                   {nil, &sharkfinv1.CreateSessionResponse{}},
	"GET /api/v1/auth/session":                                    {nil, &sharkfinv1.GetSessionResponse{}},
	"DELETE /api/v1/auth/session":                                 {},
	"POST /api/v1/auth/register":                                  {nil, &sharkfinv1.RegisteredIdentity{}},
	"POST /api/v1/channels":                                       {&sharkfinv1.CreateChannelRequest{}, &sharkfinv1.CreateChannelResponse{}},
	"POST /api/v1/channels/{channel}/join":                        {},
	"POST /api/v1/channels/{channel}/messages":                    {&sharkfinv1.SendMessageRequest{}, &sharkfinv1.SendMessageResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/reactions":    {&sharkfinv1.AddReactionRequest{}, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/messages/{id}/reactions":                        {&sharkfinv1.AddReactionRequest{}, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/channels/{channel}/ask":                         {&sharkfinv1.AskQuestionRequest{}, &sharkfinv1.AskQuestionResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/a2ui-resolve": {&sharkfinv1.ResolveQuestionRequest{}, &sharkfinv1.ResolveQuestionResponse{}},
	"POST /api/v1/messages/{id}/a2ui-resolve":                     {&sharkfinv1.ResolveQuestionRequest{}, &sharkfinv1.ResolveQuestionResponse{}},
	"POST /api/v1/webhooks":                                       {&sharkfinv1.RegisterWebhookRequest{}, &sharkfinv1.MessageWebhook{}},
	"GET /api/v1/webhooks":                                        {nil, &sharkfinv1.MessageWebhook{}}, // a bare array of them
	"GET /api/v1/media/config":                                    {nil, &sharkfinv1.MediaConfig{}},
	"POST /api/v1/channels/{channel}/attachments":                 {nil, &sharkfinv1.UploadAttachmentResponse{}}, // the body is the file
	"POST /api/v1/attachments/urls":                               {&sharkfinv1.CreateAttachmentUrlsRequest{}, &sharkfinv1.CreateAttachmentUrlsResponse{}},
	"GET /api/v1/wake/events":                                     {nil, &sharkfinv1.WakeEvent{}},

	// Called by the web UI, the CLI and agents, and typed too.
	"GET /api/v1/channels":                                                    {nil, &sharkfinv1.ChannelRecord{}}, // a bare array of them
	"GET /api/v1/channels/{channel}":                                          {nil, &sharkfinv1.ChannelRecord{}},
	"PATCH /api/v1/channels/{channel}":                                        {&sharkfinv1.UpdateChannelRequest{}, nil}, // the answer depends on the change: see channel_api.proto
	"POST /api/v1/channels/{channel}/archive":                                 {nil, &sharkfinv1.ArchiveChannelResponse{}},
	"POST /api/v1/channels/{channel}/unarchive":                               {nil, &sharkfinv1.ArchiveChannelResponse{}},
	"PUT /api/v1/channels/{channel}/notify":                                   {&sharkfinv1.SetChannelNotifyRequest{}, &sharkfinv1.SetChannelNotifyResponse{}},
	"PUT /api/v1/channels/{channel}/star":                                     {&sharkfinv1.SetChannelStarRequest{}, &sharkfinv1.ChannelStar{}},
	"GET /api/v1/channel-aliases":                                             {nil, &sharkfinv1.ChannelAlias{}}, // a bare array of them
	"POST /api/v1/channels/{channel}/aliases":                                 {&sharkfinv1.AddChannelAliasRequest{}, &sharkfinv1.ChannelAlias{}},
	"DELETE /api/v1/channel-aliases/{alias}":                                  {},
	"GET /api/v1/channels/{channel}/messages":                                 {nil, &sharkfinv1.ChannelMessage{}}, // a bare array of them
	"GET /api/v1/channels/{channel}/messages/{seq}":                           {nil, &sharkfinv1.ChannelMessage{}},
	"GET /api/v1/channels/{channel}/read-cursors":                             {nil, &sharkfinv1.ListReadCursorsResponse{}},
	"POST /api/v1/channels/{channel}/read":                                    {&sharkfinv1.MarkReadRequest{}, nil}, // the body may be empty
	"GET /api/v1/attachments/{id}":                                            {nil, &sharkfinv1.AttachmentDetails{}},
	"GET /api/v1/card-actions/{id}":                                           {nil, &sharkfinv1.StoredCardAction{}},
	"GET /api/v1/channels/{channel}/messages/{seq}/reactions":                 {nil, &sharkfinv1.ListReactionsResponse{}},
	"PUT /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}":         {nil, &sharkfinv1.AddReactionResponse{}},
	"DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}":      {nil, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/a2ui-respond":             {&sharkfinv1.AnswerQuestionRequest{}, &sharkfinv1.AnswerQuestionResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/a2ui-checklist":           {&sharkfinv1.ToggleChecklistItemRequest{}, &sharkfinv1.ToggleChecklistItemResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/card-actions":             {&sharkfinv1.ActOnCardRequest{}, &sharkfinv1.ActOnCardResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/card-updates":             {&sharkfinv1.UpdateCardRequest{}, &sharkfinv1.UpdateCardResponse{}},
	"GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}": {nil, &sharkfinv1.CardRevision{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/card-errors":              {&sharkfinv1.ReportCardErrorRequest{}, &sharkfinv1.ReportCardErrorResponse{}},
	"GET /api/v1/channels/{channel}/messages/{seq}/card-errors":               {nil, &sharkfinv1.ListCardErrorsResponse{}},
	"GET /api/v1/messages/{id}/reactions":                                     {nil, &sharkfinv1.ListReactionsResponse{}},
	"PUT /api/v1/messages/{id}/reactions/{emoji}":                             {nil, &sharkfinv1.AddReactionResponse{}},
	"DELETE /api/v1/messages/{id}/reactions/{emoji}":                          {nil, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/messages/{id}/a2ui-respond":                                 {&sharkfinv1.AnswerQuestionRequest{}, &sharkfinv1.AnswerQuestionResponse{}},
	"POST /api/v1/messages/{id}/a2ui-checklist":                               {&sharkfinv1.ToggleChecklistItemRequest{}, &sharkfinv1.ToggleChecklistItemResponse{}},
	"POST /api/v1/messages/{id}/card-actions":                                 {&sharkfinv1.ActOnCardRequest{}, &sharkfinv1.ActOnCardResponse{}},
	"POST /api/v1/messages/{id}/card-updates":                                 {&sharkfinv1.UpdateCardRequest{}, &sharkfinv1.UpdateCardResponse{}},
	"GET /api/v1/messages/{id}/card-revisions/{revision}":                     {nil, &sharkfinv1.CardRevision{}},
	"POST /api/v1/messages/{id}/card-errors":                                  {&sharkfinv1.ReportCardErrorRequest{}, &sharkfinv1.ReportCardErrorResponse{}},
	"GET /api/v1/messages/{id}/card-errors":                                   {nil, &sharkfinv1.ListCardErrorsResponse{}},
}

// untypedServiceCalls are called by a service but have no Proto type yet.
// Don't add to it: define the type in Proto first.
var untypedServiceCalls = map[string]string{
	"PATCH /api/v1/webhooks/{id}": "Flow sets the format; Proto v0.77.0 has no request type",
}

// externalCalls have a format Sharkfin doesn't own.
var externalCalls = map[string]string{
	"POST /api/v1/webhooks/alertmanager": "Alertmanager's webhook format",
	"POST /api/v1/webhooks/flow":         "Flow's HoldEvent as a Standard Webhook (workfort.flow.v1)",
}

// clientCalls are used only by the web UI, the CLI and agents, and have no
// Proto type.
var clientCalls = strings.Fields(`
	GET /api/v1/watches
	GET /api/v1/stats/messages
	GET /api/v1/a2ui/capabilities
	DELETE /api/v1/webhooks/{id}
	GET /api/v1/admin/settings
	GET /api/v1/admin/seq-map
	POST /api/v1/admin/rewrite-refs
	PUT /api/v1/admin/settings
	GET /api/v1/admin/roles
	GET /api/v1/admin/identities
	PUT /api/v1/admin/identities/{username}/role
	PUT /api/v1/admin/identities/{username}/type
	POST /api/v1/admin/identities/{username}/deactivate
	POST /api/v1/admin/identities/{username}/reactivate
	DELETE /api/v1/admin/identities/{username}/sessions
	GET /api/v1/admin/policy
	POST /api/v1/admin/policy/validate
	PUT /api/v1/admin/policy
	POST /api/v1/admin/policy/import
	GET /api/v1/admin/policy/revisions
	POST /api/v1/api-keys
	GET /api/v1/api-keys
	DELETE /api/v1/api-keys/{id}
	GET /api/v1/presence
	GET /api/v1/presence/{target}
	PUT /api/v1/me/state
	GET /api/v1/me/metadata
	PUT /api/v1/me/metadata
	PATCH /api/v1/me/metadata
	GET /api/v1/me/notification-preferences
	PUT /api/v1/me/notification-preferences
	GET /api/v1/me/reaction-wakes
	PUT /api/v1/me/reaction-wakes
	GET /api/v1/handles
	GET /api/v1/handles/{slug}
	POST /api/v1/handles/{slug}/claim
	POST /api/v1/handles/{slug}/release
	DELETE /api/v1/channels/{channel}/attachments/{id}
	GET /api/v1/attachments/{id}/share
	POST /api/v1/attachments/{id}/share
	DELETE /api/v1/attachments/{id}/share
	GET /api/v1/agent-holds
	POST /api/v1/agent-holds
	POST /api/v1/agent-holds/{id}/release
`)

var restRoute = regexp.MustCompile(`^([A-Z]+) (/api/v1/\S+)$`)

// isRESTHandlerMethod tells REST handlers from the WebSocket ones, some of
// which have the same name.
func isRESTHandlerMethod(fn *ast.FuncDecl) bool {
	if fn.Recv == nil {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "RESTHandler"
}

// daemonRoutes returns every REST route the daemon registers, with the name of
// its handler method when it is a RESTHandler's.
func daemonRoutes(t *testing.T) (routes map[string]string, bodies map[string]*ast.FuncDecl) {
	t.Helper()
	pkgs, err := parser.ParseDir(token.NewFileSet(), ".", func(i fs.FileInfo) bool {
		return !strings.HasSuffix(i.Name(), "_test.go")
	}, 0)
	require.NoError(t, err)
	routes, bodies = map[string]string{}, map[string]*ast.FuncDecl{}
	for _, file := range pkgs["daemon"].Files {
		ast.Inspect(file, func(n ast.Node) bool {
			if fn, ok := n.(*ast.FuncDecl); ok && isRESTHandlerMethod(fn) {
				bodies[fn.Name.Name] = fn
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			require.True(t, ok, "register routes with a literal pattern, so that this check sees them")
			pattern, err := strconv.Unquote(lit.Value)
			require.NoError(t, err)
			if !strings.Contains(pattern, "/api/") {
				return true
			}
			require.Regexp(t, restRoute, pattern, "register REST routes with a method")
			routes[pattern] = ""
			ast.Inspect(call.Args[1], func(n ast.Node) bool {
				if s, ok := n.(*ast.SelectorExpr); ok && strings.HasPrefix(s.Sel.Name, "handle") {
					routes[pattern] = s.Sel.Name
				}
				return true
			})
			return true
		})
	}
	require.NotEmpty(t, routes)
	return routes, bodies
}

// Every call between services has a Proto type. A new REST endpoint fails here
// until it is listed: with its types in serviceCalls when Proto has them or
// another service calls it, or in clientCalls when only the UI, the CLI or agents do.
func TestServiceEndpointsHaveProtoTypes(t *testing.T) {
	routes, bodies := daemonRoutes(t)
	listed := map[string]int{}
	for r := range serviceCalls {
		listed[r]++
	}
	for r := range untypedServiceCalls {
		listed[r]++
	}
	for r := range externalCalls {
		listed[r]++
	}
	require.Zero(t, len(clientCalls)%2)
	for i := 0; i < len(clientCalls); i += 2 {
		listed[clientCalls[i]+" "+clientCalls[i+1]]++
	}
	for r := range routes {
		require.Contains(t, listed, r, "new REST endpoint: if another service calls it, define its types in Proto and add it to serviceCalls; otherwise add it to clientCalls")
	}
	for r, n := range listed {
		require.Contains(t, routes, r, "listed but not registered")
		require.Equal(t, 1, n, "%s is in more than one list", r)
	}

	// The handler reads the body with that type, not with a struct of its own.
	for r, call := range serviceCalls {
		if call.request == nil {
			continue
		}
		fn := bodies[routes[r]]
		require.NotNil(t, fn, "%s: no handler found", r)
		used := map[string]bool{}
		ast.Inspect(fn, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				used[n.Sel.Name] = true
			case *ast.Ident:
				used[n.Name] = true
			}
			return true
		})
		name := string(call.request.ProtoReflect().Descriptor().Name())
		require.True(t, used[name] && (used["decodeRequest"] || used["decodeKnownRequest"]), "%s: %s must decode its body into %s with decodeRequest", r, routes[r], name)
	}
}
