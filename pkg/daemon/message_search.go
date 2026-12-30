// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"github.com/mark3labs/mcp-go/mcp"
	"golang.org/x/text/unicode/norm"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/messagesearch"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	defaultSearchPage = 25
	maxSearchPage     = 100
	maxSearchQuery    = 256 // code points

	// searchCursorPurpose keeps cursors of other lists from being used here.
	searchCursorPurpose = "GET /api/v1/messages/search"

	messageIndexInterval = 10 * time.Second
)

// searchRefusal is a request that breaks a rule. It never has the text of the
// query in it.
type searchRefusal string

func (e searchRefusal) Error() string { return string(e) }

const errSearchCursor = searchRefusal("invalid cursor: start again at the first page")

var (
	searchInstant = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$`)
	searchInteger = regexp.MustCompile(`^-?\d+$`)
)

// parseSearchQuery reads the query parameters of a search. An empty one is the
// same as an absent one.
func parseSearchQuery(rawQuery string) (*sharkfinv1.SearchMessagesRequest, error) {
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, searchRefusal("invalid query string")
	}
	req := &sharkfinv1.SearchMessagesRequest{}
	text := map[string]*string{"q": &req.Q, "channel": &req.Channel, "from": &req.From, "after": &req.After, "before": &req.Before, "cursor": &req.Cursor}
	for name, values := range params {
		into, known := text[name]
		if !known && name != "limit" {
			return nil, searchRefusal("unknown query parameter")
		}
		if len(values) != 1 {
			return nil, searchRefusal(name + " is given more than once")
		}
		if known {
			*into = values[0]
			continue
		}
		if values[0] == "" {
			continue
		}
		n, err := strconv.ParseInt(values[0], 10, 32)
		if err != nil || !searchInteger.MatchString(values[0]) {
			return nil, errSearchLimit
		}
		req.Limit = int32(n)
	}
	return req, nil
}

var errSearchLimit = searchRefusal(fmt.Sprintf("limit must be 1 to %d", maxSearchPage))

// messageSearch is a checked request.
type messageSearch struct {
	q, channel, from string
	after, before    time.Time
	limit            int
	cursor           string
}

func checkSearch(req *sharkfinv1.SearchMessagesRequest) (messageSearch, error) {
	s := messageSearch{q: norm.NFC.String(req.Q), channel: req.Channel, from: req.From, limit: int(req.Limit), cursor: req.Cursor}
	for _, v := range []string{req.Q, req.Channel, req.From} {
		if !utf8.ValidString(v) {
			return s, searchRefusal("the query is not valid UTF-8")
		}
	}
	if strings.TrimSpace(s.q) == "" {
		return s, searchRefusal("q is required")
	}
	if utf8.RuneCountInString(s.q) > maxSearchQuery {
		return s, searchRefusal(fmt.Sprintf("q must be at most %d characters", maxSearchQuery))
	}
	for _, bound := range []struct {
		name, value string
		into        *time.Time
	}{{"after", req.After, &s.after}, {"before", req.Before, &s.before}} {
		if bound.value == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, bound.value)
		if err != nil || !searchInstant.MatchString(bound.value) {
			return s, searchRefusal(bound.name + " must be a time in UTC, such as 2026-12-01T09:00:00Z")
		}
		*bound.into = at
	}
	if req.After != "" && req.Before != "" && !s.after.Before(s.before) {
		return s, searchRefusal("after must be earlier than before")
	}
	switch {
	case s.limit < 0 || s.limit > maxSearchPage:
		return s, errSearchLimit
	case s.limit == 0:
		s.limit = defaultSearchPage
	}
	return s, nil
}

// searchPlace is the content of a cursor: where its page ended. That the cursor is
// for the same caller and filters is only in its signature.
type searchPlace struct {
	CreatedAt time.Time `json:"t"`
	ID        int64     `json:"i"`
}

// sign returns the signature of a cursor's content for a caller and the filters.
func (s messageSearch) sign(key []byte, callerID, content string) string {
	instant := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format(time.RFC3339Nano)
	}
	bound, _ := json.Marshal([]string{searchCursorPurpose, callerID, s.q, s.channel, s.from, instant(s.after), instant(s.before), content})
	mac := hmac.New(sha256.New, key)
	mac.Write(bound)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s messageSearch) makeCursor(key []byte, callerID string, last domain.Message) (string, error) {
	raw, err := json.Marshal(searchPlace{CreatedAt: last.CreatedAt.UTC(), ID: last.ID})
	if err != nil {
		return "", err
	}
	content := base64.RawURLEncoding.EncodeToString(raw)
	return content + "." + s.sign(key, callerID, content), nil
}

func (s messageSearch) readCursor(key []byte, callerID string) (*domain.MessageSearchCursor, error) {
	content, signature, _ := strings.Cut(s.cursor, ".")
	if !hmac.Equal([]byte(signature), []byte(s.sign(key, callerID, content))) {
		return nil, errSearchCursor
	}
	var place searchPlace
	raw, err := base64.RawURLEncoding.DecodeString(content)
	if err != nil || json.Unmarshal(raw, &place) != nil {
		return nil, errSearchCursor
	}
	return &domain.MessageSearchCursor{CreatedAt: place.CreatedAt, ID: place.ID}, nil
}

// messageSearcher searches for REST and MCP.
type messageSearcher struct {
	store  domain.Store
	policy *policy.Reloader
	media  *MediaService
}

// search answers a request of a caller with the history permission. A
// searchRefusal is the caller's mistake. Whether a channel or user exists makes no
// difference that the caller could see.
func (m messageSearcher) search(ctx context.Context, caller auth.Identity, identity *domain.Identity, req *sharkfinv1.SearchMessagesRequest) (*sharkfinv1.SearchMessagesResponse, error) {
	s, err := checkSearch(req)
	if err != nil {
		return nil, err
	}
	key, err := ensureSecretKey(m.store, domain.SettingSearchCursorKey)
	if err != nil {
		return nil, err
	}
	q := domain.MessageSearchQuery{
		IdentityID: identity.ID,
		Channel:    s.channel,
		From:       s.from,
		After:      s.after,
		Before:     s.before,
		Tokens:     messagesearch.Tokens(s.q),
		Limit:      s.limit,
	}
	if s.cursor != "" {
		if q.Beyond, err = s.readCursor(key, identity.ID); err != nil {
			return nil, err
		}
	}
	out := &sharkfinv1.SearchMessagesResponse{}
	// No name has a NUL, and Postgres refuses text with one.
	if len(q.Tokens) == 0 || strings.ContainsRune(s.channel+s.from, 0) {
		return out, nil
	}
	everything := readsEveryChannel(m.store, m.policy, caller, identity.ID)
	q.Readable = func(ch *domain.Channel, member bool) bool {
		return (member || (ch.Type != "dm" && (ch.Access().Open() || everything))) &&
			checkPolicyChannelAccess(m.policy, caller, ch.UUID, ch.Name, ch.Access(), "read")
	}
	viewer := authorizer{m.store, m.policy}.viewer(identity.Username)
	q.Matches = func(msg *domain.Message) bool {
		return messagesearch.Matches(q.Tokens, viewer.fields(msg.Body, msg.CustomContent).body)
	}
	page, err := m.store.SearchMessages(ctx, q)
	if err != nil {
		return nil, err
	}
	for i := range page.Hits {
		hit := &page.Hits[i]
		msg := restChannelMessage(ctx, m.media, &hit.Channel, hit.Message, viewer)
		out.Results = append(out.Results, &sharkfinv1.SearchMessageHit{
			Message:            msg,
			ChannelUuid:        hit.Channel.UUID,
			ChannelDisplayName: hit.Channel.DisplayName,
			Snippet:            messagesearch.Snippet(q.Tokens, msg.Body),
		})
	}
	if page.More {
		if out.NextCursor, err = s.makeCursor(key, identity.ID, page.Hits[len(page.Hits)-1].Message); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// encodeSearch is wire.Marshal, but always with the list.
func encodeSearch(out *sharkfinv1.SearchMessagesResponse) ([]byte, error) {
	if len(out.Results) == 0 {
		return []byte(`{"results":[]}`), nil
	}
	return wire.Marshal(out)
}

// --- GET /api/v1/messages/search ---

// handleSearchMessages finds messages by their words in every channel and direct
// message that the caller can read. It marks nothing as read, and logs neither the
// query nor the cursor.
func (h *RESTHandler) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	var out *sharkfinv1.SearchMessagesResponse
	req, err := parseSearchQuery(r.URL.RawQuery)
	if err == nil {
		out, err = messageSearcher{h.store, h.policy, h.media}.search(r.Context(), caller, identity, req)
	}
	var refused searchRefusal
	if errors.As(err, &refused) {
		http.Error(w, refused.Error(), http.StatusBadRequest)
		return
	}
	var body []byte
	if err == nil {
		body, err = encodeSearch(out)
	}
	if err != nil {
		if r.Context().Err() == nil {
			log.Error("rest: search messages", "username", identity.Username, "err", err)
		}
		http.Error(w, "search messages failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// --- MCP search_messages ---

func (s *SharkfinMCP) handleSearchMessages(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	limit := req.GetInt("limit", 0)
	if limit < 0 || limit > maxSearchPage {
		return mcp.NewToolResultError(errSearchLimit.Error()), nil
	}
	out, err := messageSearcher{s.store, s.policy, s.media}.search(ctx, callerFromCtx(ctx), identity, &sharkfinv1.SearchMessagesRequest{
		Q:       req.GetString("q", ""),
		Channel: strings.TrimPrefix(req.GetString("channel", ""), "#"),
		From:    strings.TrimPrefix(req.GetString("from", ""), "@"),
		After:   req.GetString("after", ""),
		Before:  req.GetString("before", ""),
		Limit:   int32(limit),
		Cursor:  req.GetString("cursor", ""),
	})
	var refused searchRefusal
	if errors.As(err, &refused) {
		return mcp.NewToolResultError(refused.Error()), nil
	}
	if err != nil {
		return nil, fmt.Errorf("search messages: %w", err)
	}
	body, err := encodeSearch(out)
	if err != nil {
		return nil, fmt.Errorf("encode search results: %w", err)
	}
	return mcp.NewToolResultText(string(body)), nil
}

// --- Index ---

// messageIndexer keeps the search index current while the server runs.
type messageIndexer struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (x *messageIndexer) Close() {
	x.cancel()
	<-x.done
}

func newMessageIndexer(store domain.MessageStore, interval time.Duration) *messageIndexer {
	ctx, cancel := context.WithCancel(context.Background())
	x := &messageIndexer{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(x.done)
		for {
			more, err := store.IndexMessages(ctx)
			if ctx.Err() != nil {
				return
			}
			wait := interval
			if err != nil {
				log.Warn("search: index messages", "err", err)
			} else if more {
				wait = 20 * time.Millisecond // leaves the database to others in between
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	return x
}
