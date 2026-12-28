// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// cardError is a refused card; its text is JSON an agent can read:
// {"error":"...","errors":[{"code","surfaceId","path","message"}]}.
type cardError struct {
	errs a2uicard.Errors
	msg  string
}

func (e *cardError) Error() string {
	out := &sharkfinv1.InvalidCardError{Error: e.msg}
	for _, p := range e.errs {
		out.Errors = append(out.Errors, &sharkfinv1.CardProblem{Code: p.Code, SurfaceId: p.SurfaceID, Path: p.Path, Message: p.Message})
	}
	b, _ := marshalClient(out)
	return string(b)
}

// applyAgentCard validates raw (the `a2ui` field of a send: a JSON array of
// v1.0 messages, or a string holding it) and returns metadata with the card
// stored under domain.AgentCardKey. Empty raw leaves metadata unchanged.
// body is the plain text, which is required with a card.
func applyAgentCard(store domain.Store, metadata *string, raw json.RawMessage, body string, attachmentIDs []string) (*string, error) {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return metadata, nil
	}
	fail := func(path, msg string) error {
		return &cardError{msg: "a2ui card invalid", errs: a2uicard.Errors{{Code: a2uicard.CodeValidationFailed, Path: path, Message: msg}}}
	}
	if strings.TrimSpace(body) == "" {
		return nil, fail("", "a plain-text message is required with a card: command line and MCP readers, search, notifications and old clients see it")
	}
	if raw[0] == '"' { // the MCP and WebSocket forms may carry the JSON as a string
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fail("", "a2ui is not valid JSON")
		}
		raw = json.RawMessage(s)
	}
	msgs, err := a2uicard.ParseMessages(raw)
	if err != nil {
		return nil, fail("", err.Error())
	}
	names := map[string]string{}
	if len(attachmentIDs) > 0 {
		rows, err := store.GetAttachments(attachmentIDs)
		if err != nil {
			return nil, fmt.Errorf("load attachments: %w", err)
		}
		for _, a := range rows {
			if _, dup := names[a.Filename]; dup {
				names[a.Filename] = "" // ambiguous: refused when a card names it
			} else {
				names[a.Filename] = a.ID
			}
		}
	}
	card, errs := a2uicard.Validate(msgs, a2uicard.Options{Attachments: names})
	if len(errs) > 0 {
		return nil, &cardError{msg: "a2ui card invalid", errs: errs}
	}
	obj := map[string]json.RawMessage{}
	if metadata != nil {
		if err := json.Unmarshal([]byte(*metadata), &obj); err != nil || obj == nil {
			obj = map[string]json.RawMessage{}
		}
	}
	cb, _ := json.Marshal(card)
	// The card says which revision it is, so a client acts on the one it saw.
	cb = domain.CardWithRevision(cb, 1)
	obj[domain.AgentCardKey] = cb
	out, _ := json.Marshal(obj)
	s := string(out)
	return &s, nil
}

// isCardError reports whether err is a refused card.
func isCardError(err error) bool {
	var ce *cardError
	return errors.As(err, &ce)
}

// writeCardError answers a REST send whose card was refused, or with a plain
// 500 for anything else.
func writeCardError(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	if isCardError(err) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(err.Error() + "\n"))
		return
	}
	log.Error("rest: apply a2ui card", "err", err)
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte(`{"error":"send message failed"}` + "\n"))
}

// applyCardFor stores who may act on the card sent in metadata. Names are
// usernames, with an optional leading "@"; none means anyone who can post. Users
// the sender v may neither see nor ask are unknown to it. The policy must let
// the sender ask every one of them, or send cards for anyone; otherwise the
// error is an errAskDenied.
func applyCardFor(store domain.Store, v *directoryView, metadata *string, names []string) (*string, error) {
	_, isCard := metadataCard(metadata)
	if len(names) == 0 {
		if isCard {
			if err := checkCardTargets(store, v.pol, v.caller, nil); err != nil {
				return nil, err
			}
		}
		return metadata, nil
	}
	if !isCard {
		return nil, errors.New("for needs a2ui: it limits who may act on a card")
	}
	var list []string
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimPrefix(strings.TrimSpace(n), "@")
		if n == "" || len(n) > 64 {
			return nil, errors.New("for: each name must be a username of 1 to 64 characters")
		}
		if !seen[n] {
			seen[n] = true
			list = append(list, n)
			// A typo would make a card nobody can act on.
			i, err := store.GetIdentityByUsername(n)
			if err != nil || (v.limited() && !v.sees(*i) && !v.pol.CanAsk(v.caller, targetPerson(*i))) {
				return nil, fmt.Errorf("for: unknown user %q", n)
			}
		}
	}
	if len(list) > 50 {
		return nil, errors.New("for: at most 50 names")
	}
	if err := checkCardTargets(store, v.pol, v.caller, list); err != nil {
		return nil, err
	}
	obj := map[string]json.RawMessage{}
	if metadata != nil {
		_ = json.Unmarshal([]byte(*metadata), &obj)
	}
	b, _ := json.Marshal(list)
	obj[domain.CardForKey] = b
	out, _ := json.Marshal(obj)
	s := string(out)
	return &s, nil
}
