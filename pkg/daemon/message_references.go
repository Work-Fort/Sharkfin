// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	defaultReferencesPage = 50
	maxReferencesPage     = 200
)

var (
	// errReferenceTarget is the one answer for a target that is missing, removed or
	// not the caller's to read.
	errReferenceTarget = errors.New("message not found")
	errReferenceCursor = errors.New("invalid cursor: start again at the first page")
)

// referenceRequestError is a request that breaks the rules, whatever its target is.
type referenceRequestError struct{ msg string }

func (e referenceRequestError) Error() string { return e.msg }

// decimal is a number without a sign or leading zeros.
var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// parseReferencesRequest reads a request from the path and query.
func parseReferencesRequest(channel, seq, rawQuery string) (*sharkfinv1.ListMessageReferencesRequest, error) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, referenceRequestError{"invalid query"}
	}
	req := &sharkfinv1.ListMessageReferencesRequest{Channel: channel}
	if req.Seq, err = strconv.ParseInt(seq, 10, 64); err != nil || !decimal.MatchString(seq) {
		return nil, referenceRequestError{"invalid seq"}
	}
	for name, values := range q {
		if len(values) != 1 {
			return nil, referenceRequestError{fmt.Sprintf("%s is given more than once", name)}
		}
		switch v := values[0]; name {
		case "limit":
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || !decimal.MatchString(v) {
				return nil, referenceRequestError{fmt.Sprintf("limit must be 1 to %d", maxReferencesPage)}
			}
			req.Limit = int32(n)
		case "order":
			req.Order = v
		case "cursor":
			req.Cursor = v
		default:
			return nil, referenceRequestError{fmt.Sprintf("unknown query parameter %q", name)}
		}
	}
	return req, checkReferencesRequest(req)
}

// checkReferencesRequest checks req and fills in its defaults.
func checkReferencesRequest(req *sharkfinv1.ListMessageReferencesRequest) error {
	if req.Seq <= 0 {
		return referenceRequestError{"invalid seq"}
	}
	switch {
	case req.Limit < 0 || req.Limit > maxReferencesPage:
		return referenceRequestError{fmt.Sprintf("limit must be 1 to %d", maxReferencesPage)}
	case req.Limit == 0:
		req.Limit = defaultReferencesPage
	}
	switch req.Order {
	case "":
		req.Order = "asc"
	case "asc", "desc":
	default:
		return referenceRequestError{"order must be asc or desc"}
	}
	return nil
}

// referenceCursorDomain keeps the authentication codes apart from those of any
// other use of a key.
const referenceCursorDomain = "sharkfin message references cursor v1"

// referenceCursor is where a page ended. It only continues the same list: that of
// one caller, target and order.
type referenceCursor struct {
	Caller      string `json:"c"`
	ChannelUUID string `json:"u"`
	Seq         int64  `json:"n"`
	Order       string `json:"o"`
	SentAt      string `json:"t"`
	ID          int64  `json:"i"`
}

func referenceCursorMAC(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(referenceCursorDomain))
	mac.Write([]byte{0})
	mac.Write(payload)
	return mac.Sum(nil)
}

func (c referenceCursor) encode(key []byte) (string, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(append(referenceCursorMAC(key, payload), payload...)), nil
}

// decodeReferenceCursor returns where the list that want describes goes on. The
// position in want is ignored.
func decodeReferenceCursor(key []byte, cursor string, want referenceCursor) (*domain.MessagePosition, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil || len(raw) <= sha256.Size {
		return nil, errReferenceCursor
	}
	mac, payload := raw[:sha256.Size], raw[sha256.Size:]
	if !hmac.Equal(mac, referenceCursorMAC(key, payload)) {
		return nil, errReferenceCursor
	}
	var got referenceCursor
	if err := json.Unmarshal(payload, &got); err != nil {
		return nil, errReferenceCursor
	}
	want.SentAt, want.ID = got.SentAt, got.ID
	if got != want {
		return nil, errReferenceCursor
	}
	return &domain.MessagePosition{SentAt: got.SentAt, ID: got.ID}, nil
}

const referenceCursorKeyBytes = 32

// referenceCursorKey returns the stored key and makes it on first use. Of several
// servers that do so at once, all get the same one. A damaged key is an error and
// is never replaced.
func referenceCursorKey(store domain.SettingsStore) ([]byte, error) {
	raw, err := store.GetSetting(domain.SettingReferenceCursorKey)
	if errors.Is(err, domain.ErrSettingNotFound) {
		key := make([]byte, referenceCursorKeyBytes)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("make reference cursor key: %w", err)
		}
		raw, err = store.InitSetting(domain.SettingReferenceCursorKey, hex.EncodeToString(key))
	}
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != referenceCursorKeyBytes {
		return nil, errors.New("the stored reference cursor key is damaged") // without its value
	}
	return key, nil
}

// referenceLister lists the references of messages, over REST and MCP.
type referenceLister struct {
	store  domain.Store
	policy *policy.Reloader
	media  *MediaService
}

// list answers a request that checkReferencesRequest accepted, for a caller with the
// history permission. It moves no read cursor.
func (l referenceLister) list(ctx context.Context, caller auth.Identity, identity *domain.Identity, req *sharkfinv1.ListMessageReferencesRequest) (*sharkfinv1.ListMessageReferencesResponse, error) {
	target, err := l.store.GetChannelByRef(req.Channel)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return nil, errReferenceTarget
	}
	if err != nil {
		return nil, err
	}
	if !checkPolicyChannelAccess(l.policy, caller, target.UUID, target.Name, target.Access(), "read") {
		return nil, errReferenceTarget
	}
	if ok, err := memberOrOpen(l.store, l.policy, caller, target, identity.ID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errReferenceTarget
	}
	// Before the cursor: without a target there is no list that it could belong to.
	if _, err := l.store.GetMessageBySeq(target.ID, req.Seq); errors.Is(err, domain.ErrMessageNotFound) {
		return nil, errReferenceTarget
	} else if err != nil {
		return nil, err
	}

	key, err := referenceCursorKey(l.store)
	if err != nil {
		return nil, err
	}
	place := referenceCursor{Caller: identity.ID, ChannelUUID: target.UUID, Seq: req.Seq, Order: req.Order}
	everything := readsEveryChannel(l.store, l.policy, caller, identity.ID)
	q := domain.MessageReferenceQuery{
		TargetChannelID: target.ID,
		TargetSeq:       req.Seq,
		IdentityID:      identity.ID,
		NewestFirst:     req.Order == "desc",
		Limit:           int(req.Limit),
		Readable: func(ch *domain.Channel, member bool) bool {
			return (member || (ch.Type != "dm" && (ch.Access().Open() || everything))) &&
				checkPolicyChannelAccess(l.policy, caller, ch.UUID, ch.Name, ch.Access(), "read")
		},
	}
	if req.Cursor != "" {
		if q.After, err = decodeReferenceCursor(key, req.Cursor, place); err != nil {
			return nil, err
		}
	}
	page, err := l.store.ListMessageReferences(q)
	if errors.Is(err, domain.ErrMessageNotFound) {
		return nil, errReferenceTarget
	}
	if err != nil {
		return nil, err
	}

	out := &sharkfinv1.ListMessageReferencesResponse{TargetChannelUuid: target.UUID, TargetChannel: target.Name, TargetSeq: req.Seq}
	viewer := authorizer{l.store, l.policy}.viewer(identity.Username)
	for i := range page.References {
		r := &page.References[i]
		out.References = append(out.References, &sharkfinv1.MessageReference{
			Message:            restChannelMessage(ctx, l.media, &r.Channel, r.Message, viewer),
			ChannelUuid:        r.Channel.UUID,
			ChannelDisplayName: r.Channel.DisplayName,
		})
	}
	if page.Next != nil {
		place.SentAt, place.ID = page.Next.SentAt, page.Next.ID
		if out.NextCursor, err = place.encode(key); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// --- GET /api/v1/channels/{channel}/messages/{seq}/references ---

func (h *RESTHandler) handleListMessageReferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	req, err := parseReferencesRequest(r.PathValue("channel"), r.PathValue("seq"), r.URL.RawQuery)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := referenceLister{h.store, h.policy, h.media}.list(r.Context(), caller, identity, req)
	switch {
	case errors.Is(err, errReferenceTarget):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	case errors.Is(err, errReferenceCursor):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		log.Error("rest: list message references", "username", identity.Username, "err", err)
		http.Error(w, "list references failed", http.StatusInternalServerError)
		return
	}
	body, err := wire.Marshal(out)
	if err != nil {
		log.Error("rest: encode message references", "err", err)
		http.Error(w, "list references failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// --- list_message_references ---

func newListMessageReferencesTool() mcp.Tool {
	return mcp.NewTool("list_message_references",
		mcp.WithDescription("List the later messages that link to the message #channel#seq, in every channel and direct message you can read. Marks nothing as read."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID of the message")),
		mcp.WithNumber("seq", mcp.Required(), mcp.Description("Number of the message in that channel (the N in #channel#N), not its global ID")),
		mcp.WithNumber("limit", mcp.Description("Maximum number of messages to return (default 50, max 200)")),
		mcp.WithString("order", mcp.Enum("asc", "desc"), mcp.Description("asc (default): oldest first; desc: newest first")),
		mcp.WithString("cursor", mcp.Description("next_cursor of the page before, with the same channel, seq and order")),
	)
}

// wholeNumber reads an optional number that must be whole and fit in bits.
func wholeNumber(req mcp.CallToolRequest, name string, bits int) (int64, error) {
	invalid := referenceRequestError{"invalid " + name}
	switch v := req.GetArguments()[name].(type) {
	case nil:
		return 0, nil
	case float64:
		n, err := strconv.ParseInt(strconv.FormatFloat(v, 'f', -1, 64), 10, bits)
		if err != nil {
			return 0, invalid
		}
		return n, nil
	case string:
		n, err := strconv.ParseInt(v, 10, bits)
		if err != nil || !decimal.MatchString(v) {
			return 0, invalid
		}
		return n, nil
	}
	return 0, invalid
}

func (s *SharkfinMCP) handleListMessageReferences(ctx context.Context, call mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	seq, err := wholeNumber(call, "seq", 64)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	limit, err := wholeNumber(call, "limit", 32)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	req := &sharkfinv1.ListMessageReferencesRequest{
		Channel: call.GetString("channel", ""), Seq: seq, Limit: int32(limit), Order: call.GetString("order", ""), Cursor: call.GetString("cursor", ""),
	}
	if err := checkReferencesRequest(req); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	out, err := referenceLister{s.store, s.policy, s.media}.list(ctx, callerFromCtx(ctx), identity, req)
	if errors.Is(err, errReferenceTarget) || errors.Is(err, errReferenceCursor) {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err != nil {
		return nil, fmt.Errorf("list references: %w", err)
	}
	data, err := wire.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode references: %w", err)
	}
	return mcp.NewToolResultText(string(data)), nil
}
