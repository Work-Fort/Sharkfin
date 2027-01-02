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

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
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
	"POST /api/v1/auth/session":                                             {nil, &sharkfinv1.CreateSessionResponse{}},
	"GET /api/v1/auth/session":                                              {nil, &sharkfinv1.GetSessionResponse{}},
	"DELETE /api/v1/auth/session":                                           {},
	"POST /api/v1/auth/register":                                            {nil, &sharkfinv1.RegisteredIdentity{}},
	"PUT /api/v1/me/avatar":                                                 {nil, &sharkfinv1.MyAvatarResponse{}},
	"DELETE /api/v1/me/avatar":                                              {},
	"GET /api/v1/avatars/{avatar_ref}":                                      {}, // a redirect or the file
	"GET /api/v1/me/status":                                                 {nil, &sharkfinv1.MyStatus{}},
	"PUT /api/v1/me/status":                                                 {&sharkfinv1.SetMyStatusRequest{}, &sharkfinv1.MyStatus{}},
	"DELETE /api/v1/me/status":                                              {nil, &sharkfinv1.MyStatus{}},
	"GET /api/v1/auto-away-policy":                                          {nil, &sharkfinv1.AutoAwayPolicy{}},
	"PUT /api/v1/auto-away-policy":                                          {&sharkfinv1.SetAutoAwayPolicyRequest{}, &sharkfinv1.AutoAwayPolicy{}},
	"GET /api/v1/me/auto-away":                                              {nil, &sharkfinv1.MyAutoAwayResponse{}},
	"PUT /api/v1/me/auto-away":                                              {&sharkfinv1.SetMyAutoAwayRequest{}, &sharkfinv1.MyAutoAwayResponse{}},
	"GET /api/v1/me/preferences":                                            {nil, &sharkfinv1.UserPreferences{}},
	"PATCH /api/v1/me/preferences":                                          {&sharkfinv1.UpdateUserPreferencesRequest{}, &sharkfinv1.UserPreferences{}},
	"GET /api/v1/channels/{channel}/live-designs":                           {nil, &sharkfinv1.ListLiveDesignsResponse{}},
	"POST /api/v1/live-designs":                                             {&sharkfinv1.StartLiveDesignRequest{}, &sharkfinv1.LiveDesignSession{}},
	"GET /api/v1/live-designs/{id}":                                         {nil, &sharkfinv1.LiveDesignSession{}},
	"PATCH /api/v1/live-designs/{id}":                                       {&sharkfinv1.PublishLiveDesignRevisionRequest{}, &sharkfinv1.LiveDesignSession{}},
	"POST /api/v1/live-designs/{id}/end":                                    {&sharkfinv1.EndLiveDesignRequest{}, &sharkfinv1.LiveDesignSession{}},
	"POST /api/v1/live-designs/{id}/errors":                                 {&sharkfinv1.ReportLiveDesignErrorRequest{}, &sharkfinv1.ReportLiveDesignErrorResponse{}},
	"POST /api/v1/live-designs/access-check":                                {&sharkfinv1.CheckLiveDesignAccessRequest{}, &sharkfinv1.CheckLiveDesignAccessResponse{}},
	"POST /api/v1/live-designs/owner-check":                                 {&sharkfinv1.CheckLiveDesignOwnerSessionRequest{}, &sharkfinv1.CheckLiveDesignOwnerSessionResponse{}},
	"POST /api/v1/channels":                                                 {&sharkfinv1.CreateChannelRequest{}, &sharkfinv1.CreateChannelResponse{}},
	"POST /api/v1/channels/{channel}/join":                                  {},
	"POST /api/v1/provisioning/channels/preview":                            {&sharkfinv1.PreviewChannelProvisioningRequest{}, &sharkfinv1.PreviewChannelProvisioningResponse{}},
	"POST /api/v1/provisioning/channels":                                    {&sharkfinv1.ProvisionChannelRequest{}, &sharkfinv1.ProvisionChannelResponse{}},
	"POST /api/v1/provisioning/channels/{channel_uuid}/conditional-archive": {&sharkfinv1.ConditionalArchiveChannelRequest{}, &sharkfinv1.ConditionalArchiveChannelResponse{}},
	"POST /api/v1/channels/{channel}/messages":                              {&sharkfinv1.SendMessageRequest{}, &sharkfinv1.SendMessageResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/reactions":              {&sharkfinv1.AddReactionRequest{}, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/messages/{id}/reactions":                                  {&sharkfinv1.AddReactionRequest{}, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/channels/{channel}/ask":                                   {&sharkfinv1.AskQuestionRequest{}, &sharkfinv1.AskQuestionResponse{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/a2ui-resolve":           {&sharkfinv1.ResolveQuestionRequest{}, &sharkfinv1.ResolveQuestionResponse{}},
	"POST /api/v1/messages/{id}/a2ui-outcome":                               {&sharkfinv1.UpdatePromptOutcomeRequest{}, &sharkfinv1.UpdatePromptOutcomeResponse{}},
	"POST /api/v1/messages/{id}/a2ui-resolve":                               {&sharkfinv1.ResolveQuestionRequest{}, &sharkfinv1.ResolveQuestionResponse{}},
	"GET /api/v1/channels/{channel}/messages/{seq}/references":              {nil, &sharkfinv1.ListMessageReferencesResponse{}}, // path and query are a ListMessageReferencesRequest
	"GET /api/v1/messages/search":                                           {nil, &sharkfinv1.SearchMessagesResponse{}},        // the query is a SearchMessagesRequest
	"GET /api/v1/me/decisions":                                              {nil, &sharkfinv1.ListMyDecisionsResponse{}},       // the query is a ListMyDecisionsRequest
	"GET /v1/storage/usage":                                                 {nil, &commonv1.StorageUsage{}},                    // the query is a GetStorageUsageRequest
	"GET /api/v1/storage/attachments":                                       {nil, &sharkfinv1.ListAttachmentStorageResponse{}}, // the query is a ListAttachmentStorageRequest
	"POST /api/v1/storage/attachments/prune/preview":                        {&sharkfinv1.PreviewAttachmentPruneRequest{}, &sharkfinv1.PreviewAttachmentPruneResponse{}},
	"POST /api/v1/storage/attachments/prune":                                {&sharkfinv1.ExecuteAttachmentPruneRequest{}, &sharkfinv1.ExecuteAttachmentPruneResponse{}},
	"GET /api/v1/admin/storage/retention":                                   {nil, &sharkfinv1.GetAttachmentRetentionPolicyResponse{}}, // the query is a GetAttachmentRetentionPolicyRequest
	"PUT /api/v1/admin/storage/retention":                                   {&sharkfinv1.UpdateAttachmentRetentionPolicyRequest{}, &sharkfinv1.UpdateAttachmentRetentionPolicyResponse{}},
	"GET /api/v1/usage/activity":                                            {nil, &sharkfinv1.GetSharkfinUsageActivityResponse{}},
	"POST /api/v1/webhooks":                                                 {&sharkfinv1.RegisterWebhookRequest{}, &sharkfinv1.MessageWebhook{}},
	"GET /api/v1/webhooks":                                                  {nil, &sharkfinv1.MessageWebhook{}}, // a bare array of them
	"PATCH /api/v1/webhooks/{id}":                                           {&sharkfinv1.UpdateWebhookRequest{}, &sharkfinv1.MessageWebhook{}},
	"PUT /api/v1/channels/{channel}/messages/{seq}/reactions/custom/{custom_emoji_id}":    {nil, &sharkfinv1.AddReactionResponse{}},
	"DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/custom/{custom_emoji_id}": {nil, &sharkfinv1.AddReactionResponse{}},
	"PUT /api/v1/messages/{id}/reactions/custom/{custom_emoji_id}":                        {nil, &sharkfinv1.AddReactionResponse{}},
	"DELETE /api/v1/messages/{id}/reactions/custom/{custom_emoji_id}":                     {nil, &sharkfinv1.AddReactionResponse{}},
	"GET /api/v1/custom-media":                                                      {nil, &sharkfinv1.ListCustomMediaResponse{}},
	"POST /api/v1/custom-media":                                                     {nil, &sharkfinv1.CustomMediaAsset{}}, // the body is multipart
	"PATCH /api/v1/custom-media/{id}":                                               {&sharkfinv1.UpdateCustomMediaRequest{}, &sharkfinv1.CustomMediaAsset{}},
	"DELETE /api/v1/custom-media/{id}":                                              {nil, &sharkfinv1.RetireCustomMediaResponse{}},
	"GET /api/v1/custom-media/{id}/content":                                         {},
	"GET /api/v1/custom-media/{id}/still":                                           {},
	"GET /api/v1/admin/custom-media/audit":                                          {nil, &sharkfinv1.ListCustomMediaAuditResponse{}},
	"GET /api/v1/admin/custom-media/limits":                                         {nil, &sharkfinv1.CustomMediaLimits{}},
	"PUT /api/v1/admin/custom-media/limits":                                         {&sharkfinv1.CustomMediaLimits{}, &sharkfinv1.CustomMediaLimits{}},
	"GET /api/v1/media/config":                                                      {nil, &sharkfinv1.MediaConfig{}},
	"POST /api/v1/channels/{channel}/attachments":                                   {nil, &sharkfinv1.UploadAttachmentResponse{}}, // the body is the file
	"POST /api/v1/channels/{channel}/attachments/direct-uploads":                    {&sharkfinv1.InitDirectUploadRequest{}, &sharkfinv1.InitDirectUploadResponse{}},
	"POST /api/v1/channels/{channel}/attachments/direct-uploads/{upload_id}/commit": {&sharkfinv1.CommitDirectUploadRequest{}, &sharkfinv1.UploadAttachmentResponse{}},
	"POST /api/v1/attachments/urls":                                                 {&sharkfinv1.CreateAttachmentUrlsRequest{}, &sharkfinv1.CreateAttachmentUrlsResponse{}},
	"POST /api/v1/attachments/{id}/check-access":                                    {&sharkfinv1.CheckAttachmentAccessRequest{}, &sharkfinv1.CheckAttachmentAccessResponse{}},
	"GET /api/v1/wake/events":                                                       {nil, &sharkfinv1.WakeEvent{}},
	"POST /api/v1/wake/check-target":                                                {&sharkfinv1.CheckWakeTargetRequest{}, &sharkfinv1.CheckWakeTargetResponse{}},

	"GET /api/v1/policy/setup-grants/rules":               {nil, &commonv1.ListSetupGrantRulesResponse{}},
	"POST /api/v1/policy/setup-grants/rules/enable":       {&commonv1.EnableSetupGrantsRequest{}, &commonv1.EnableSetupGrantsResponse{}},
	"POST /api/v1/policy/setup-grants/rules/disable":      {&commonv1.DisableSetupGrantsRequest{}, &commonv1.DisableSetupGrantsResponse{}},
	"GET /api/v1/policy/setup-grants/grants":              {nil, &commonv1.ListSetupGrantsResponse{}}, // the query is a ListSetupGrantsRequest
	"POST /api/v1/policy/setup-grants/grants/revoke":      {&commonv1.RevokeSetupGrantRequest{}, &commonv1.RevokeSetupGrantResponse{}},
	"POST /api/v1/policy/setup-grants/grants/bulk-revoke": {&commonv1.BulkRevokeSetupGrantsRequest{}, &commonv1.BulkRevokeSetupGrantsResponse{}},
	"GET /api/v1/policy/shared":                           {nil, &policyv1.GetPolicyResponse{}},
	"PUT /api/v1/policy/shared":                           {&policyv1.ReplacePolicyRequest{}, &policyv1.ReplacePolicyResponse{}},
	"POST /api/v1/policy/shared/validate":                 {&policyv1.ValidatePolicyRequest{}, &policyv1.ValidatePolicyResponse{}},
	"POST /api/v1/policy/shared/eval":                     {&policyv1.EvalPolicyRequest{}, &policyv1.EvalPolicyResponse{}},
	"GET /api/v1/policy/shared/capabilities":              {nil, &policyv1.ListCapabilitiesResponse{}},
	"GET /api/v1/policy/shared/revisions":                 {nil, &policyv1.ListPolicyRevisionsResponse{}},
	"GET /api/v1/policy/shared/revisions/{revision}":      {nil, &policyv1.GetPolicyRevisionResponse{}},
	"POST /api/v1/policy/shared/rollback":                 {&policyv1.RollbackPolicyRequest{}, &policyv1.RollbackPolicyResponse{}},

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
	"GET /api/v1/attachments/{id}/share":                                      {nil, &sharkfinv1.GetAttachmentShareResponse{}},
	"POST /api/v1/attachments/{id}/share":                                     {&sharkfinv1.CreateAttachmentShareRequest{}, &sharkfinv1.AttachmentShareLink{}}, // or an AttachmentShareExistsError
	"DELETE /api/v1/attachments/{id}/share":                                   {},
	"GET /api/v1/stats/messages":                                              {nil, &sharkfinv1.GetMessageStatsResponse{}},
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
	"POST /api/v1/messages/reactions/batch":                                   {&sharkfinv1.BatchListReactionsRequest{}, &sharkfinv1.BatchListReactionsResponse{}},
	"GET /api/v1/messages/{id}/reactions":                                     {nil, &sharkfinv1.ListReactionsResponse{}},
	"PUT /api/v1/messages/{id}/reactions/{emoji}":                             {nil, &sharkfinv1.AddReactionResponse{}},
	"DELETE /api/v1/messages/{id}/reactions/{emoji}":                          {nil, &sharkfinv1.AddReactionResponse{}},
	"POST /api/v1/messages/{id}/a2ui-respond":                                 {&sharkfinv1.AnswerQuestionRequest{}, &sharkfinv1.AnswerQuestionResponse{}},
	"POST /api/v1/messages/{id}/a2ui-checklist":                               {&sharkfinv1.ToggleChecklistItemRequest{}, &sharkfinv1.ToggleChecklistItemResponse{}},
	"POST /api/v1/messages/{id}/card-actions":                                 {&sharkfinv1.ActOnCardRequest{}, &sharkfinv1.ActOnCardResponse{}},
	"POST /api/v1/messages/{id}/card-updates":                                 {&sharkfinv1.UpdateCardRequest{}, &sharkfinv1.UpdateCardResponse{}},
	"GET /api/v1/messages/{id}/card-revisions/{revision}":                     {nil, &sharkfinv1.CardRevision{}},
	"POST /api/v1/channels/{channel}/messages/{seq}/card-function-calls":      {&sharkfinv1.CallCardFunctionRequest{}, &sharkfinv1.CallCardFunctionResponse{}},
	"POST /api/v1/messages/{id}/card-function-calls":                          {&sharkfinv1.CallCardFunctionRequest{}, &sharkfinv1.CallCardFunctionResponse{}},
	"POST /api/v1/card-function-calls/{call_id}/respond":                      {&sharkfinv1.RespondCardFunctionRequest{}, &sharkfinv1.RespondCardFunctionResponse{}},
	"POST /api/v1/messages/{id}/card-errors":                                  {&sharkfinv1.ReportCardErrorRequest{}, &sharkfinv1.ReportCardErrorResponse{}},
	"DELETE /api/v1/messages/{id}/link-previews":                              {},
	"GET /api/v1/messages/{id}/link-previews/{index}/{asset}":                 {}, // a redirect or the file
	"GET /api/v1/messages/{id}/card-errors":                                   {nil, &sharkfinv1.ListCardErrorsResponse{}},

	"GET /api/v1/watches":                                      {nil, &sharkfinv1.ChannelWatch{}}, // a bare array of them
	"GET /api/v1/admin/settings":                               {nil, &sharkfinv1.GetServerSettingsResponse{}},
	"PUT /api/v1/admin/settings":                               {&sharkfinv1.SetServerSettingRequest{}, &sharkfinv1.SetServerSettingResponse{}},
	"GET /api/v1/admin/seq-map":                                {nil, &sharkfinv1.MessageSeqMap{}},
	"POST /api/v1/admin/rewrite-refs":                          {&sharkfinv1.RewriteMessageRefsRequest{}, &sharkfinv1.RewriteMessageRefsResponse{}},
	"GET /api/v1/admin/roles":                                  {nil, &sharkfinv1.ListChatRolesResponse{}},
	"GET /api/v1/admin/identities":                             {nil, &sharkfinv1.ListChatIdentitiesResponse{}},
	"PUT /api/v1/admin/identities/{username}/role":             {&sharkfinv1.SetChatIdentityRoleRequest{}, &sharkfinv1.SetChatIdentityRoleResponse{}},
	"PUT /api/v1/admin/identities/{username}/type":             {&sharkfinv1.SetChatIdentityTypeRequest{}, &sharkfinv1.SetChatIdentityTypeResponse{}},
	"POST /api/v1/admin/identities/{username}/deactivate":      {nil, &sharkfinv1.ChatIdentityActivation{}},
	"POST /api/v1/admin/identities/{username}/reactivate":      {nil, &sharkfinv1.ChatIdentityActivation{}},
	"POST /api/v1/admin/external-identities/deactivate":        {&sharkfinv1.DeactivateExternalIdentityRequest{}, &sharkfinv1.ChatIdentityActivation{}},
	"DELETE /api/v1/admin/identities/{username}/sessions":      {},
	"GET /api/v1/admin/policy":                                 {nil, &sharkfinv1.GetSharkfinPolicyResponse{}},
	"PUT /api/v1/admin/policy":                                 {&sharkfinv1.SetSharkfinPolicyRequest{}, &sharkfinv1.SetSharkfinPolicyResponse{}},
	"POST /api/v1/admin/policy/validate":                       {&sharkfinv1.ValidateSharkfinPolicyRequest{}, &sharkfinv1.ValidateSharkfinPolicyResponse{}},
	"POST /api/v1/admin/policy/import":                         {&sharkfinv1.ImportSharkfinPolicyRequest{}, &sharkfinv1.ImportSharkfinPolicyResponse{}},
	"GET /api/v1/admin/policy/revisions":                       {nil, &sharkfinv1.ListSharkfinPolicyRevisionsResponse{}},
	"POST /api/v1/api-keys":                                    {&sharkfinv1.CreateSharkfinApiKeyRequest{}, &sharkfinv1.SharkfinApiKey{}},
	"GET /api/v1/api-keys":                                     {nil, &sharkfinv1.SharkfinApiKey{}}, // a bare array of them
	"DELETE /api/v1/api-keys/{id}":                             {},
	"GET /api/v1/presence":                                     {nil, &sharkfinv1.ListUserPresenceResponse{}},
	"GET /api/v1/presence/{target}":                            {nil, &sharkfinv1.UserPresence{}},
	"GET /api/v1/me/sidebar-order":                             {nil, &sharkfinv1.GetSidebarOrderResponse{}},
	"PUT /api/v1/me/sidebar-order/{parent_channel_id}":         {&sharkfinv1.SetSidebarOrderRequest{}, &sharkfinv1.SidebarOrder{}},
	"PUT /api/v1/me/state":                                     {&sharkfinv1.SetPresenceStateRequest{}, &sharkfinv1.UserPresence{}},
	"GET /api/v1/me/metadata":                                  {nil, &sharkfinv1.MyMetadataResponse{}},
	"PUT /api/v1/me/metadata":                                  {&sharkfinv1.PublishedMetadata{}, &sharkfinv1.MyMetadataResponse{}},
	"PATCH /api/v1/me/metadata":                                {&structpb.Struct{}, &sharkfinv1.MyMetadataResponse{}},
	"GET /api/v1/me/notifications":                             {nil, &sharkfinv1.GetNotificationsResponse{}},
	"GET /api/v1/push/sender-info":                             {nil, &sharkfinv1.GetPushSenderInfoResponse{}},
	"GET /api/v1/me/push-registrations":                        {nil, &sharkfinv1.ListPushRegistrationsResponse{}},
	"POST /api/v1/me/push-registrations":                       {&sharkfinv1.RegisterPushEndpointRequest{}, &sharkfinv1.PushRegistrationMetadata{}},
	"DELETE /api/v1/me/push-registrations/{registration_id}":   {},
	"GET /api/v1/me/notification-preferences":                  {nil, &sharkfinv1.NotificationModes{}},
	"PUT /api/v1/me/notification-preferences":                  {&sharkfinv1.NotificationModes{}, &sharkfinv1.NotificationModes{}},
	"GET /api/v1/me/reaction-wakes":                            {nil, &sharkfinv1.ReactionWakeModes{}},
	"PUT /api/v1/me/reaction-wakes":                            {&sharkfinv1.SetReactionWakeModeRequest{}, &sharkfinv1.ReactionWakeModes{}},
	"GET /api/v1/me/wake-channels":                             {nil, &sharkfinv1.ListWakeChannelsResponse{}}, // the query is a ListWakeChannelsRequest
	"PUT /api/v1/me/wake-channels/{channel}":                   {nil, &sharkfinv1.WakeChannel{}},
	"DELETE /api/v1/me/wake-channels/{channel}":                {},
	"GET /api/v1/channels/{channel}/wake-agents":               {nil, &sharkfinv1.ListWakeAgentsResponse{}}, // the query is a ListWakeAgentsRequest
	"PUT /api/v1/channels/{channel}/wake-agents/{username}":    {nil, &sharkfinv1.WakeAgent{}},
	"DELETE /api/v1/channels/{channel}/wake-agents/{username}": {},
	"GET /api/v1/handles":                                      {nil, &sharkfinv1.Handle{}}, // a bare array of them
	"GET /api/v1/handles/{slug}":                               {nil, &sharkfinv1.Handle{}},
	"DELETE /api/v1/handles/{slug}":                            {},
	"POST /api/v1/handles/{slug}/claim":                        {nil, &sharkfinv1.HandleHolderChange{}},
	"POST /api/v1/handles/{slug}/release":                      {nil, &sharkfinv1.HandleHolderChange{}},
	"GET /api/v1/agent-holds":                                  {nil, &flowv1.ActiveHoldResponse{}},
	"POST /api/v1/agent-holds":                                 {&sharkfinv1.HoldMessageSenderRequest{}, &flowv1.Hold{}},
	"POST /api/v1/agent-holds/{id}/release":                    {&sharkfinv1.ReleaseMessageSenderHoldRequest{}, &flowv1.Hold{}}, // or a flowv1.HoldConflict
}

// ownDecoders read a body that isn't decoded into its type, with the reason.
var ownDecoders = map[string]string{
	"PUT /api/v1/me/metadata":                                               "domain.ParseIdentityMetadata refuses unknown keys and long values by name; TestIdentityMetadataFieldsMatchProto compares the keys",
	"PATCH /api/v1/me/metadata":                                             "a merge patch: null removes a key",
	"POST /api/v1/provisioning/channels/preview":                            "serveProvisioning refuses unknown fields and audiences with a ProvisioningError",
	"POST /api/v1/provisioning/channels":                                    "serveProvisioning",
	"POST /api/v1/provisioning/channels/{channel_uuid}/conditional-archive": "serveProvisioning",
}

// untypedServiceCalls are called by a service but have no Proto type yet.
// Don't add to it: define the type in Proto first.
var untypedServiceCalls = map[string]string{}

// externalCalls have a format Sharkfin doesn't own.
var externalCalls = map[string]string{
	"POST /api/v1/webhooks/alertmanager": "Alertmanager's webhook format",
	"POST /api/v1/webhooks/flow":         "Flow's HoldEvent as a Standard Webhook (workfort.flow.v1)",
}

// clientCalls are used only by the web UI, the CLI and agents, and have no
// Proto type.
var clientCalls = strings.Fields(`
	GET /api/v1/a2ui/capabilities
	GET /api/v1/media/share-config
	DELETE /api/v1/webhooks/{id}
	GET /api/v1/admin/policy/activation
	POST /api/v1/admin/policy/activation
	DELETE /api/v1/admin/policy/activation
	DELETE /api/v1/channels/{channel}/attachments/{id}
	PUT /api/v1/channels/{channel}/attachments/{id}/poster
`)

var restRoute = regexp.MustCompile(`^([A-Z]+) (/api/v1/\S+|/v1/storage/usage)$`)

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
			if !strings.Contains(pattern, "/api/") && !strings.Contains(pattern, "/v1/storage/") {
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
		if call.request == nil || ownDecoders[r] != "" {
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
		require.True(t, used[name] && (used["decodeRequest"] || used["decodeKnownRequest"] || used["decodeKnownMembers"] || used["decodeStorageRequest"]), "%s: %s must decode its body into %s with decodeRequest", r, routes[r], name)
	}
}

// The keys a person may publish are those of the Proto type.
func TestIdentityMetadataFieldsMatchProto(t *testing.T) {
	fields := (&sharkfinv1.PublishedMetadata{}).ProtoReflect().Descriptor().Fields()
	names := make([]string, fields.Len())
	for i := range names {
		names[i] = string(fields.Get(i).Name())
	}
	require.ElementsMatch(t, names, domain.IdentityMetadataFields)
}
