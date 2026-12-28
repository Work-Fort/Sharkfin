// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// strictEnv has the agent builder and the people person-one and person-two in
// one team, and all three in the private channel "room". They may write in
// every channel, so only the rules for DMs and cards limit them.
type strictEnv struct {
	*parityEnv
	room string
}

const strictPolicyBase = `"groups": {"super_admin": ["root"]},
	"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}]`

// builderStrict lets builder send cards to person-one and nothing else.
const builderStrict = `{` + strictPolicyBase + `, "strict_senders": ["builder"],
	"prompts": {"ask": [{"from": ["builder"], "to": ["person-one"]}]}}`

func newStrictEnv(t *testing.T, e *provisionEnv, raw string) *strictEnv {
	t.Helper()
	rest := NewRESTHandler(e.store, e.hub, nil)
	rest.SetPolicy(e.rel)
	rest.SetTeams(e.dir)
	const msg = "/api/v1/channels/{channel}/messages/{seq}/"
	for route, fn := range map[string]http.HandlerFunc{
		"POST /api/v1/channels/{channel}/ask": rest.handleAsk,
		"POST " + msg + "reactions":           rest.handlePostReaction,
		"PUT " + msg + "reactions/{emoji}":    rest.handleAddReaction,
		"DELETE " + msg + "reactions/{emoji}": rest.handleRemoveReaction,
		"POST " + msg + "a2ui-respond":        rest.handleAnswer,
		"POST " + msg + "a2ui-checklist":      rest.handleChecklistToggle,
		"POST " + msg + "card-actions":        rest.handleCardAction,
		"POST " + msg + "card-updates":        rest.handleCardUpdate,
	} {
		e.mux.HandleFunc(route, fn)
	}
	_, err := e.store.CreateChannel("room", false, []string{e.ids["builder"], e.ids["person-one"], e.ids["person-two"]}, "channel")
	require.NoError(t, err)
	e.setPolicy(raw)
	return &strictEnv{parityEnv: &parityEnv{provisionEnv: e, conns: map[string]*websocket.Conn{}}, room: "room"}
}

func (e *strictEnv) dm(a, b string) string {
	e.t.Helper()
	name, _, err := e.store.OpenDM(e.ids[a], e.ids[b], b)
	require.NoError(e.t, err)
	return name
}

func (e *strictEnv) messages(channel string) []domain.Message {
	e.t.Helper()
	ch, err := e.store.GetChannelByName(channel)
	require.NoError(e.t, err)
	list, err := e.store.GetMessages(ch.ID, nil, nil, 200, nil)
	require.NoError(e.t, err)
	return list
}

// request sends JSON over REST. A refusal must be a 403.
func (e *strictEnv) request(who, method, path string, body obj) (bool, string) {
	e.t.Helper()
	b, err := json.Marshal(body)
	require.NoError(e.t, err)
	req := httptest.NewRequest(method, "/api/v1/channels/"+path, strings.NewReader(string(b)))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), e.identity(who)))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code/100 != 2 {
		require.Equal(e.t, http.StatusForbidden, rec.Code, "%s %s: %s", method, path, rec.Body.String())
	}
	return rec.Code/100 == 2, rec.Body.String()
}

// strictOps are the writes under test. msg is the message they act on, if any.
type strictOps struct {
	name                               string
	send, ask, card                    func(e *strictEnv, who, ch string, targets ...string) (bool, string)
	react, unreact, answer, tick, edit func(e *strictEnv, who, ch string, seq int64) (bool, string)
}

func with(base obj, targets []string) obj {
	if len(targets) > 0 {
		base["for"] = targets
	}
	return base
}

const strictCardUpdate = `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"t_ok","component":"Text","text":"Changed"}]}}]`

var strictTransports = []strictOps{
	{
		name: "rest",
		send: func(e *strictEnv, who, ch string, _ ...string) (bool, string) {
			return e.request(who, "POST", ch+"/messages", obj{"body": "hi"})
		},
		ask: func(e *strictEnv, who, ch string, targets ...string) (bool, string) {
			return e.request(who, "POST", ch+"/ask", with(obj{"question": "Q?", "options": []obj{{"id": "A", "label": "a"}, {"id": "B", "label": "b"}}}, targets))
		},
		card: func(e *strictEnv, who, ch string, targets ...string) (bool, string) {
			return e.request(who, "POST", ch+"/messages", with(obj{"body": "card", "a2ui": json.RawMessage(formCard)}, targets))
		},
		react: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			put, _ := e.request(who, "PUT", fmt.Sprintf("%s/messages/%d/reactions/🎉", ch, seq), nil)
			ok, answer := e.request(who, "POST", fmt.Sprintf("%s/messages/%d/reactions", ch, seq), obj{"emoji": "👍"})
			require.Equal(e.t, ok, put)
			return ok, answer
		},
		unreact: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.request(who, "DELETE", fmt.Sprintf("%s/messages/%d/reactions/👍", ch, seq), nil)
		},
		answer: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.request(who, "POST", fmt.Sprintf("%s/messages/%d/a2ui-respond", ch, seq), obj{"choices": []string{"A"}})
		},
		tick: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.request(who, "POST", fmt.Sprintf("%s/messages/%d/a2ui-checklist", ch, seq), obj{"item_id": "A", "checked": true})
		},
		edit: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.request(who, "POST", fmt.Sprintf("%s/messages/%d/card-updates", ch, seq), obj{"a2ui": json.RawMessage(strictCardUpdate)})
		},
	},
	{
		name: "ws",
		send: func(e *strictEnv, who, ch string, _ ...string) (bool, string) {
			return e.call(e.conn(who), "send_message", obj{"channel": ch, "body": "hi"})
		},
		ask: func(e *strictEnv, who, ch string, targets ...string) (bool, string) {
			return e.call(e.conn(who), "ask", with(obj{"channel": ch, "question": "Q?", "options": []obj{{"id": "A", "label": "a"}, {"id": "B", "label": "b"}}}, targets))
		},
		card: func(e *strictEnv, who, ch string, targets ...string) (bool, string) {
			return e.call(e.conn(who), "send_message", with(obj{"channel": ch, "body": "card", "a2ui": json.RawMessage(formCard)}, targets))
		},
		react: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.call(e.conn(who), "reaction_add", obj{"channel": ch, "seq": seq, "emoji": "👍"})
		},
		unreact: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.call(e.conn(who), "reaction_remove", obj{"channel": ch, "seq": seq, "emoji": "👍"})
		},
		answer: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.call(e.conn(who), "a2ui_respond", obj{"channel": ch, "seq": seq, "choices": []string{"A"}})
		},
		tick: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.call(e.conn(who), "a2ui_checklist_toggle", obj{"channel": ch, "seq": seq, "item_id": "A", "checked": true})
		},
		edit: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.call(e.conn(who), "a2ui_card_update", obj{"channel": ch, "seq": seq, "a2ui": json.RawMessage(strictCardUpdate)})
		},
	},
	{
		name: "mcp",
		send: func(e *strictEnv, who, ch string, _ ...string) (bool, string) {
			return e.tool(who, e.mcp.handleSendMessage, obj{"channel": ch, "message": "hi"})
		},
		ask: func(e *strictEnv, who, ch string, targets ...string) (bool, string) {
			return e.tool(who, e.mcp.handleAsk, with(obj{"channel": ch, "question": "Q?", "options": []any{"A:a", "B:b"}}, targets))
		},
		card: func(e *strictEnv, who, ch string, targets ...string) (bool, string) {
			return e.tool(who, e.mcp.handleSendMessage, with(obj{"channel": ch, "message": "card", "a2ui": formCard}, targets))
		},
		react: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.tool(who, e.mcp.handleReactionAdd, obj{"channel": ch, "seq": float64(seq), "emoji": "👍"})
		},
		unreact: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.tool(who, e.mcp.handleReactionRemove, obj{"channel": ch, "seq": float64(seq), "emoji": "👍"})
		},
		answer: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.tool(who, e.mcp.handleAnswer, obj{"channel": ch, "seq": float64(seq), "choices": []any{"A"}})
		},
		tick: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.tool(who, e.mcp.handleChecklistToggle, obj{"channel": ch, "seq": float64(seq), "item_id": "A", "checked": true})
		},
		edit: func(e *strictEnv, who, ch string, seq int64) (bool, string) {
			return e.tool(who, e.mcp.handleUpdateCard, obj{"channel": ch, "seq": float64(seq), "a2ui": strictCardUpdate})
		},
	},
}

// check runs one write and requires that a refused one names the policy and
// stores nothing.
func (e *strictEnv) check(want bool, ch, what string, write func() (bool, string)) {
	e.t.Helper()
	before := len(e.messages(ch))
	ok, answer := write()
	require.Equal(e.t, want, ok, "%s: %s", what, answer)
	if !want {
		require.Contains(e.t, answer, "permission denied by policy", what)
		require.Len(e.t, e.messages(ch), before, what)
	}
}

// eachStrict runs a test on every store and transport.
func eachStrict(t *testing.T, raw string, run func(t *testing.T, e *strictEnv, op strictOps)) {
	for _, op := range strictTransports {
		t.Run(op.name, func(t *testing.T) {
			eachProvisionStore(t, func(t *testing.T, pe *provisionEnv) { run(t, newStrictEnv(t, pe, raw), op) })
		})
	}
}

// The acceptance pair of #workfort-architecture#2101, under one policy.
func TestStrictSender_AcceptancePair(t *testing.T) {
	eachStrict(t, builderStrict, func(t *testing.T, e *strictEnv, op strictOps) {
		withOne, withTwo := e.dm("builder", "person-one"), e.dm("builder", "person-two")
		post := func(want bool, ch, what string, fn func(*strictEnv, string, string, ...string) (bool, string), who string, targets ...string) {
			t.Helper()
			e.check(want, ch, who+" "+what, func() (bool, string) { return fn(e, who, ch, targets...) })
		}
		post(true, e.room, "sends in a channel", op.send, "builder")
		for what, card := range map[string]func(*strictEnv, string, string, ...string) (bool, string){"question": op.ask, "card": op.card} {
			post(true, e.room, what+" for person-one", card, "builder", "person-one")
			post(false, e.room, what+" for a teammate", card, "builder", "person-two")
			post(false, e.room, what+" for both", card, "builder", "person-one", "person-two")
			post(false, e.room, what+" for itself", card, "builder", "builder")
			post(false, e.room, what+" for anyone", card, "builder")
			post(false, withOne, what+" in a dm", card, "builder", "person-one")

			post(true, e.room, what+" for a teammate", card, "person-two", "builder")
			post(true, e.room, what+" for person-one", card, "person-two", "person-one")
			post(true, e.room, what+" for itself", card, "person-two", "person-two")
			post(true, e.room, what+" for anyone", card, "person-two")
			post(true, withTwo, what+" in a dm", card, "person-two", "builder")
		}
		post(false, withTwo, "dm to a teammate", op.send, "builder")
		post(false, withOne, "dm to person-one", op.send, "builder")
		post(true, withTwo, "dm to a teammate", op.send, "person-two")
	})
}

func TestStrictSender_DMGrantIsNoCardGrant(t *testing.T) {
	raw := `{` + strictPolicyBase + `, "strict_senders": ["builder"], "dms": [{"from": ["builder"], "to": ["person-one"]}]}`
	eachStrict(t, raw, func(t *testing.T, e *strictEnv, op strictOps) {
		dm := e.dm("builder", "person-one")
		e.check(true, dm, "send", func() (bool, string) { return op.send(e, "builder", dm) })
		for _, ch := range []string{dm, e.room} {
			e.check(false, ch, "ask", func() (bool, string) { return op.ask(e, "builder", ch, "person-one") })
			e.check(false, ch, "card", func() (bool, string) { return op.card(e, "builder", ch, "person-one") })
			e.check(false, ch, "open card", func() (bool, string) { return op.card(e, "builder", ch) })
		}
	})
}

// person-one may message person-two, who may read that but not write back.
func TestDMPolicy_OneDirection(t *testing.T) {
	raw := `{` + strictPolicyBase + `, "dms": [{"from": ["person-one"], "to": ["person-two"]}]}`
	eachStrict(t, raw, func(t *testing.T, e *strictEnv, op strictOps) {
		// Not teammates here: that would allow both directions.
		e.changeTeam(func(team *domain.Team) { team.Members = team.Members[1:] })
		dm := e.dm("person-one", "person-two")
		last := func() int64 { list := e.messages(dm); return maxSeq(list) }

		e.check(true, dm, "send", func() (bool, string) { return op.send(e, "person-one", dm) })
		plain := last()
		e.check(true, dm, "ask", func() (bool, string) { return op.ask(e, "person-one", dm, "person-two") })
		question := last()
		ok, answer := e.request("person-one", "POST", dm+"/ask", obj{"question": "Do", "checklist": true, "options": []obj{{"id": "A", "label": "a"}}})
		require.True(t, ok, answer)
		checklist := last()
		e.check(true, dm, "card", func() (bool, string) { return op.card(e, "person-one", dm, "person-two") })
		card := last()
		e.check(true, dm, "react", func() (bool, string) { return op.react(e, "person-one", dm, plain) })
		e.check(true, dm, "edit", func() (bool, string) { return op.edit(e, "person-one", dm, card) })

		for _, tr := range parityTransports {
			if tr.name == op.name {
				ok, answer := tr.read(e.parityEnv, "person-two", dm)
				require.True(t, ok, answer)
				require.Contains(t, answer, "hi")
			}
		}
		e.check(false, dm, "send", func() (bool, string) { return op.send(e, "person-two", dm) })
		e.check(false, dm, "ask", func() (bool, string) { return op.ask(e, "person-two", dm) })
		e.check(false, dm, "card", func() (bool, string) { return op.card(e, "person-two", dm) })
		e.check(false, dm, "react", func() (bool, string) { return op.react(e, "person-two", dm, plain) })
		e.check(false, dm, "unreact", func() (bool, string) { return op.unreact(e, "person-two", dm, plain) })
		e.check(false, dm, "answer", func() (bool, string) { return op.answer(e, "person-two", dm, question) })
		e.check(false, dm, "tick", func() (bool, string) { return op.tick(e, "person-two", dm, checklist) })
		e.check(false, dm, "edit", func() (bool, string) { return op.edit(e, "person-two", dm, card) })
		action := obj{"revision": 2, "click_id": "c1", "action": obj{"name": "approve", "sourceComponentId": "ok"}, "confirmed_text": "Approve"}
		e.check(false, dm, "card action", func() (bool, string) {
			if op.name != "rest" {
				action["channel"], action["seq"] = dm, card
				return e.call(e.conn("person-two"), "a2ui_card_action", action)
			}
			return e.request("person-two", "POST", fmt.Sprintf("%s/messages/%d/card-actions", dm, card), action)
		})
	})
}

func maxSeq(list []domain.Message) (seq int64) {
	for _, m := range list {
		seq = max(seq, m.Seq)
	}
	return seq
}

func TestDMPolicy_WithOneself(t *testing.T) {
	eachStrict(t, builderStrict, func(t *testing.T, e *strictEnv, op strictOps) {
		_, err := e.store.CreateChannel("dm-self", false, []string{e.ids["builder"]}, "dm")
		require.NoError(t, err)
		e.check(true, "dm-self", "send", func() (bool, string) { return op.send(e, "builder", "dm-self") })
		e.check(true, "dm-self", "react", func() (bool, string) { return op.react(e, "builder", "dm-self", 1) })
		// The channel's own rules still count.
		e.setPolicy(`{"channels": [{"channel": "*", "read": ["*"]}]}`)
		ok, answer := op.send(e, "builder", "dm-self")
		require.False(t, ok, answer)
	})
}

// A change to the policy or a team counts at once, also on open connections.
func TestDMPolicy_ChangesApplyToOpenDMs(t *testing.T) {
	team := `{` + strictPolicyBase + `, "dms": []}`
	for name, tighten := range map[string]func(e *strictEnv){
		"left the team": func(e *strictEnv) { e.changeTeam(func(team *domain.Team) { team.Members = team.Members[1:] }) },
		"strict sender": func(e *strictEnv) {
			e.setPolicy(`{` + strictPolicyBase + `, "dms": [], "strict_senders": ["person-one"]}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachStrict(t, team, func(t *testing.T, e *strictEnv, op strictOps) {
				dm := e.dm("person-one", "person-two")
				e.check(true, dm, "send", func() (bool, string) { return op.send(e, "person-one", dm) })
				e.check(true, dm, "card", func() (bool, string) { return op.card(e, "person-one", dm, "person-two") })
				card := maxSeq(e.messages(dm))
				e.check(true, dm, "react", func() (bool, string) { return op.react(e, "person-one", dm, 1) })

				tighten(e)
				e.check(false, dm, "send", func() (bool, string) { return op.send(e, "person-one", dm) })
				e.check(false, dm, "react", func() (bool, string) { return op.react(e, "person-one", dm, 1) })
				e.check(false, dm, "unreact", func() (bool, string) { return op.unreact(e, "person-one", dm, 1) })
				e.check(false, dm, "edit", func() (bool, string) { return op.edit(e, "person-one", dm, card) })
				for _, tr := range parityTransports {
					if tr.name == op.name {
						ok, answer := tr.read(e.parityEnv, "person-one", dm)
						require.True(t, ok, answer)
					}
				}
			})
		})
	}
}

// Outside DMs, a card is updated under the rules of now too.
func TestStrictSender_CardUpdates(t *testing.T) {
	eachStrict(t, builderStrict, func(t *testing.T, e *strictEnv, op strictOps) {
		e.check(true, e.room, "card", func() (bool, string) { return op.card(e, "builder", e.room, "person-one") })
		targeted := maxSeq(e.messages(e.room))
		e.setPolicy(`{` + strictPolicyBase + `, "strict_senders": ["builder"], "prompts": {"untargeted": ["builder"]}}`)
		e.check(true, e.room, "open card", func() (bool, string) { return op.card(e, "builder", e.room) })
		open := maxSeq(e.messages(e.room))

		edit := func(want bool, seq int64) {
			t.Helper()
			e.check(want, e.room, "edit", func() (bool, string) { return op.edit(e, "builder", e.room, seq) })
		}
		edit(false, targeted)
		edit(true, open)
		e.setPolicy(builderStrict)
		edit(true, targeted)
		edit(false, open)
	})
}

func TestDMPolicy_FailsClosed(t *testing.T) {
	open := `{` + strictPolicyBase + `}`
	eachStrict(t, open, func(t *testing.T, e *strictEnv, op strictOps) {
		dm := e.dm("person-one", "person-two") // before dm-three, which OpenDM would find
		_, err := e.store.CreateChannel("dm-three", false, []string{e.ids["builder"], e.ids["person-one"], e.ids["person-two"]}, "dm")
		require.NoError(t, err)
		e.check(false, "dm-three", "three members", func() (bool, string) { return op.send(e, "person-one", "dm-three") })

		e.check(true, dm, "send", func() (bool, string) { return op.send(e, "person-one", dm) })
		conn := e.conn("person-one")
		e.rel.SetPolicy(policy.DenyAll(), nil)
		before := len(e.messages(dm))
		if op.name == "ws" { // the others don't let the caller in at all
			ok, answer := e.call(conn, "send_message", obj{"channel": dm, "body": "hi"})
			require.False(t, ok, answer)
		}
		ch, err := e.store.GetChannelByName(dm)
		require.NoError(t, err)
		status, err := requireDMPeer(e.store, e.rel, e.identity("person-one"), ch, e.ids["person-one"])
		require.ErrorIs(t, err, errDMWriteDenied, "teammates too")
		require.Equal(t, http.StatusForbidden, status)
		require.Len(t, e.messages(dm), before)
	})
}

// A hidden name and one that doesn't exist get the same answer.
func TestStrictSender_UnknownTargets(t *testing.T) {
	eachStrict(t, builderStrict, func(t *testing.T, e *strictEnv, op strictOps) {
		_, denied := op.ask(e, "builder", e.room, "person-two")
		_, unknown := op.ask(e, "builder", e.room, "nobody-here")
		require.Equal(t, strings.ReplaceAll(denied, "person-two", "X"), strings.ReplaceAll(unknown, "nobody-here", "X"))
	})
}
