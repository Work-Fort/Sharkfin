// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	serviceCardPath = "/api/v1/channels/design/messages"
	// serviceCardPolicy lets the service "bot" post, but send no card that people act on.
	serviceCardPolicy = `{"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}], "strict_senders": ["bot"], "prompts": {"ask": [], "untargeted": ["kazw"]}}`
	openCardPolicy    = `{"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}]}`
	displayA2UI       = `[{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"hi"}]}}]`
)

var serviceCards = map[string]string{
	"full": `{"layout":"full","tone":"danger","icon":"x_circle","title":"Checks failed","subtitle":"Compute · wi_1",` +
		`"summary":"Move shared storage","notice":{"tone":"warning","icon":"alert_triangle","text":"Changes 4 files of the tests"},` +
		`"items":[{"tone":"danger","icon":"x_circle","label":"image","action_label":"See the log","url":"https://example.com/log"}],` +
		`"action":{"label":"Open run","url":"https://example.com/runs/7"},"items_overflow_count":7}`,
	"comment": `{"layout":"comment","subtitle":"Example item","actor":{"username":"kazw","verb":"commented"},` +
		`"markdown":"First **paragraph**.\n\n- one\n- two\n\n@all \u003cb\u003enot HTML\u003c/b\u003e","action":{"label":"Open comment","url":"/flow/items/wi_1"},"ref_label":"wi_1"}`,
	"slim": `{"layout":"slim","tone":"success","icon":"git_merge","title":"Merged: Example","context_label":"Compute","action":{"url":"/flow/items/wi_1"}}`,
}

func newServiceCardFixture(t *testing.T) (*promptFixture, func(doc string)) {
	t.Helper()
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	setPolicy := func(doc string) {
		pol, err := policy.Parse([]byte(doc))
		require.NoError(t, err)
		rel := policy.NewDynamicReloader(pol, []byte(doc))
		rest.SetPolicy(rel)
		f.hub.SetPolicy(rel)
	}
	setPolicy(serviceCardPolicy)
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-updates", rest.handleCardUpdate)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/reactions", rest.handlePostReaction)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-respond", rest.handleAnswer)
	return f, setPolicy
}

func TestServiceCardParity(t *testing.T) {
	f, setPolicy := newServiceCardFixture(t)

	for layout, card := range serviceCards {
		t.Run("restricted service sends "+layout, func(t *testing.T) {
			sub := f.hub.bus.Subscribe(domain.EventMessageNew)
			defer sub.Close()
			const text = "Plain text for @kazw: `flow items get wi_1`"
			body := fmt.Sprintf(`{"body":%q,"mentions":["kazw"],"idempotency_key":"k-%s","service_card":%s}`, text, layout, card)

			var sent, again sharkfinv1.SendMessageResponse
			requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, serviceCardPath, body).Body.Bytes(), &sent)
			requireProtoAnswer(t, f.call(t, http.StatusOK, http.MethodPost, serviceCardPath, body).Body.Bytes(), &again)
			require.Equal(t, sent.GetId(), again.GetId())
			require.Equal(t, sent.GetMetadata(), again.GetMetadata(), "a retry answers with the same card")

			// One event, so one ping; notifications and push take its plain body.
			ev := (<-sub.Events()).Payload.(domain.MessageEvent)
			require.Equal(t, text, ev.Body)
			require.Equal(t, []string{"kazw"}, ev.Mentions)
			require.True(t, ev.MentionsExplicit)
			select {
			case extra := <-sub.Events():
				t.Fatalf("a retry sent another event: %+v", extra)
			case <-time.After(50 * time.Millisecond):
			}

			msg, err := f.store.GetMessageByID(sent.GetId())
			require.NoError(t, err)
			require.Equal(t, text, msg.Body)
			require.Equal(t, []string{"kazw"}, msg.Mentions, "@all in the card's Markdown mentions nobody")

			list := f.call(t, http.StatusOK, http.MethodGet, serviceCardPath, "")
			var history []struct {
				ID          int64           `json:"id"`
				Body        string          `json:"body"`
				ServiceCard json.RawMessage `json:"service_card"`
			}
			require.NoError(t, json.Unmarshal(list.Body.Bytes(), &history))
			found := false
			for _, m := range history {
				if m.ID == sent.GetId() {
					found = true
					require.Equal(t, text, m.Body)
					require.JSONEq(t, card, string(m.ServiceCard))
				}
			}
			require.True(t, found)

			// A reaction approves nothing: there is nothing to answer.
			at := fmt.Sprintf("%s/%d", serviceCardPath, sent.GetSeq())
			rec := f.doReq(f.kaz, http.MethodPost, at+"/reactions", `{"emoji":"👍"}`)
			require.Less(t, rec.Code, 300, rec.Body.String())
			rec = f.doReq(f.kaz, http.MethodPost, at+"/a2ui-respond", `{"choices":["A"]}`)
			require.GreaterOrEqual(t, rec.Code, 400)
			msg, err = f.store.GetMessageByID(sent.GetId())
			require.NoError(t, err)
			require.Empty(t, msg.PromptResponses)

			// Nor can it be updated into a card that people act on.
			f.call(t, http.StatusBadRequest, http.MethodPost, at+"/card-updates", `{"a2ui":`+displayA2UI+`}`)
		})
	}

	t.Run("the same sender may not send or update an interactive card", func(t *testing.T) {
		a2ui := `{"body":"Pick one","a2ui":` + displayA2UI + `}`
		f.call(t, http.StatusForbidden, http.MethodPost, serviceCardPath, a2ui)
		f.call(t, http.StatusForbidden, http.MethodPost, serviceCardPath, strings.TrimSuffix(a2ui, "}")+`,"for":["kazw"]}`)

		setPolicy(openCardPolicy)
		var sent sharkfinv1.SendMessageResponse
		requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, serviceCardPath, a2ui).Body.Bytes(), &sent)
		setPolicy(serviceCardPolicy)
		f.call(t, http.StatusForbidden, http.MethodPost, fmt.Sprintf("%s/%d/card-updates", serviceCardPath, sent.GetSeq()),
			`{"a2ui":[{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"root","component":"Text","text":"new"}]}}]}`)
	})
}

func TestServiceCard_Refusals(t *testing.T) {
	f, setPolicy := newServiceCardFixture(t)
	setPolicy(openCardPolicy)
	slim := func(extra string) string { return `{"layout":"slim","title":"x"` + extra + `}` }
	full := func(extra string) string { return `{"layout":"full","title":"x"` + extra + `}` }
	action := func(url string) string {
		b, _ := json.Marshal(url)
		return full(`,"action":{"label":"Open","url":` + string(b) + `}`)
	}
	items := make([]string, maxServiceCardItems+1)
	for i := range items {
		items[i] = `{"label":"x"}`
	}
	cards := map[string]string{
		"no layout":             `{"title":"x"}`,
		"unknown layout":        `{"layout":"huge","title":"x"}`,
		"unknown tone":          full(`,"tone":"pink"`),
		"unknown icon":          full(`,"icon":"<svg>"`),
		"notice tone":           full(`,"notice":{"text":"x","tone":"pink"}`),
		"notice icon":           full(`,"notice":{"text":"x","icon":"flow"}`),
		"empty notice":          full(`,"notice":{"icon":"info"}`),
		"item tone":             full(`,"items":[{"label":"x","tone":"pink"}]`),
		"item icon":             full(`,"items":[{"label":"x","icon":"pink"}]`),
		"item without a label":  full(`,"items":[{}]`),
		"item url without text": full(`,"items":[{"label":"x","url":"/a"}]`),
		"item text without url": full(`,"items":[{"label":"x","action_label":"Log"}]`),
		"item url":              full(`,"items":[{"label":"x","action_label":"Log","url":"javascript:alert(1)"}]`),
		"too many items":        full(`,"items":[` + strings.Join(items, ",") + `]`),
		"negative overflow":     full(`,"items_overflow_count":-1`),
		"no title on full":      `{"layout":"full","summary":"x"}`,
		"no title on slim":      `{"layout":"slim"}`,
		"title of controls":     `{"layout":"slim","title":"\u202e\u0007 "}`,
		"no actor on comment":   `{"layout":"comment","markdown":"x"}`,
		"button without text":   full(`,"action":{"url":"/a"}`),
		"action without url":    slim(`,"action":{"label":"Open"}`),
		"long title":            `{"layout":"slim","title":"` + strings.Repeat("x", maxServiceCardHeading+1) + `"}`,
		"long summary":          full(`,"summary":"` + strings.Repeat("x", maxServiceCardText+1) + `"`),
		"long markdown":         `{"layout":"comment","actor":{"username":"a"},"markdown":"` + strings.Repeat("x", maxServiceCardMarkdown+1) + `"}`,
		"wrong type":            `"card"`,
	}
	for _, url := range []string{
		"javascript:alert(1)", "JavaScript:alert(1)", "data:text/html,x", "http://example.com", "//evil.example", `/\evil.example`,
		"/\t/evil.example", "/\n/evil.example", " https://example.com", "https://", "https:///x", "https:example.com", "ftp://x",
		"https://example.com@evil.example/", "relative", "#x", "?x", "/a\u202eb", "/" + strings.Repeat("x", maxServiceCardURL),
	} {
		cards["url "+url[:min(len(url), 40)]] = action(url)
	}
	for name, card := range cards {
		t.Run(name, func(t *testing.T) {
			f.call(t, http.StatusBadRequest, http.MethodPost, serviceCardPath, `{"body":"text","service_card":`+card+`}`)
		})
	}

	ok := slim("")
	for name, body := range map[string]string{
		"no body":                `{"service_card":` + ok + `}`,
		"blank body":             `{"body":" \n","service_card":` + ok + `}`,
		"with a2ui":              `{"body":"x","service_card":` + ok + `,"a2ui":` + displayA2UI + `}`,
		"with a2ui_prompt":       `{"body":"x","service_card":` + ok + `,"a2ui_prompt":{"kind":"question"}}`,
		"with a prompt metadata": `{"body":"x","service_card":` + ok + `,"metadata":{"a2ui_prompt":{}}}`,
		"with for":               `{"body":"x","service_card":` + ok + `,"for":["kazw"]}`,
		"unchecked in metadata":  `{"body":"x","metadata":{"service_card":{"layout":"slim","title":"x"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f.call(t, http.StatusBadRequest, http.MethodPost, serviceCardPath, body)
		})
	}
	t.Run("null is no card", func(t *testing.T) {
		rec := f.call(t, http.StatusCreated, http.MethodPost, serviceCardPath, `{"body":"x","service_card":null}`)
		require.NotContains(t, rec.Body.String(), "service_card")
	})
}

func TestServiceCard_CleansTexts(t *testing.T) {
	card := &sharkfinv1.ServiceCard{
		Layout: "comment", Title: " a\u202eb\nc\u2066\x00 ",
		Actor:    &sharkfinv1.ServiceCardActor{DisplayName: "S\u200fam"},
		Markdown: "one\r\n\n- two\t\u202ex\x07",
		Items:    []*sharkfinv1.ServiceCardItem{{Label: "l\u061c1"}},
	}
	require.NoError(t, cleanServiceCard(card))
	require.Equal(t, "ab c", card.Title)
	require.Equal(t, "Sam", card.Actor.DisplayName)
	require.Equal(t, "one\n\n- two\tx", card.Markdown)
	require.Equal(t, "l1", card.Items[0].Label)
}

// The web client sends over the WebSocket, and reads history and new messages there.
func TestServiceCard_WebSocket(t *testing.T) {
	wsIdempotencyBackends(t, func(t *testing.T, e *wsIdempotencyEnv) {
		conn := e.dial("bob")
		request := func(kind string, d string) (bool, json.RawMessage, []json.RawMessage) {
			require.NoError(t, conn.WriteJSON(map[string]any{"type": kind, "ref": kind, "d": json.RawMessage(d)}))
			var pushed []json.RawMessage
			for {
				var env struct {
					Type string          `json:"type"`
					Ref  string          `json:"ref"`
					OK   *bool           `json:"ok"`
					D    json.RawMessage `json:"d"`
				}
				require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
				require.NoError(t, conn.ReadJSON(&env))
				if env.Type == "message.new" {
					pushed = append(pushed, env.D)
				}
				if env.Ref == kind {
					return env.OK != nil && *env.OK, env.D, pushed
				}
			}
		}
		ok, d, _ := request("send_message", `{"channel":"eng","body":"text","service_card":{"layout":"slim","title":"x","action":{"url":"//evil"}}}`)
		require.False(t, ok)
		require.Contains(t, string(d), "action.url")
		ok, d, _ = request("send_message", `{"channel":"eng","body":"text","service_card":`+serviceCards["slim"]+`}`)
		require.True(t, ok, string(d))

		ok, d, pushed := request("history", `{"channel":"eng"}`)
		require.True(t, ok, string(d))
		var h struct {
			Messages []json.RawMessage `json:"messages"`
		}
		require.NoError(t, json.Unmarshal(d, &h))
		require.Len(t, h.Messages, 1)
		for _, raw := range append(h.Messages, pushed...) {
			var m struct {
				ServiceCard json.RawMessage `json:"service_card"`
			}
			require.NoError(t, json.Unmarshal(raw, &m))
			require.JSONEq(t, serviceCards["slim"], string(m.ServiceCard))
		}
	})
}

func TestServiceCard_Broadcast(t *testing.T) {
	md := `{"service_card":` + serviceCards["slim"] + `}`
	require.Equal(t, "Merged: Example", metadataServiceCard(&md).GetTitle())
	for _, bad := range []string{`{}`, `{"service_card":null}`, `{"service_card":5}`, `{"service_card":{}}`, `not JSON "service_card"`} {
		require.Nil(t, metadataServiceCard(&bad), bad)
	}
	require.Nil(t, metadataServiceCard(nil))
}
