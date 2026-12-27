// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media/webptest"
)

// The name of an asset reaches nobody without emoji:use, on any way out.
func TestCustomMediaIsRedactedWithoutPermission(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		f := newCMFixture(t, dsn)
		hooks := make(chan string, 8)
		hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			hooks <- string(b)
		}))
		t.Cleanup(hook.Close)
		f.upload("cm_wave1", "EMOJI", "wave", "Waving hand")
		f.upload("cm_ship1", "STICKER", "ship-it", "Ship it")
		ch, err := f.store.GetChannelByRef("design")
		require.NoError(t, err)
		service, err := f.store.UpsertIdentity("key:relay", "relay", "relay", "service", "no-emoji")
		require.NoError(t, err)
		require.NoError(t, f.store.SetUserRole("relay", "no-emoji"))
		require.NoError(t, f.store.AddChannelMember(ch.ID, service.ID))
		_, err = f.store.RegisterWebhook(service.ID, hook.URL, domain.WebhookFormatLegacy)
		require.NoError(t, err)
		require.NoError(t, f.store.SetChannelNotifyLevel(ch.ID, f.ids["eve"], domain.NotifyAll))
		f.post("ada", fmt.Sprintf(`{"body":"Hi :wave: @eve","custom_emoji_spans":[{"start":3,"end":9,"asset_id":%q}]}`, f.syms["cm_wave1"]))
		f.reaction("bob", "cm_wave1")
		first := f.syms["s7"]
		f.post("ada", fmt.Sprintf(`{"body":":ship-it:","sticker_id":%q}`, f.syms["cm_ship1"]))

		check := func(where, got, want string) {
			t.Helper()
			require.Contains(t, got, want, where)
			for _, secret := range []string{"wave", "Waving", "ship-it", "Ship it", f.syms["cm_wave1"], f.syms["cm_ship1"]} {
				require.NotContains(t, got, secret, where)
			}
		}
		isMessage := func(fr wsFrame) bool { return fr.Type == "message.new" }
		check("socket", string(f.next(f.ws["eve"], "message", isMessage).D), "Hi :emoji: @eve")
		check("reaction", string(f.next(f.ws["eve"], "reaction", func(fr wsFrame) bool { return fr.Type == "reaction.added" }).D), `"emoji":":emoji:"`)
		check("sticker", string(f.next(f.ws["eve"], "sticker", isMessage).D), ":sticker:")
		check("history", string(f.must("eve", http.MethodGet, "/api/v1/channels/design/messages", "", http.StatusOK)), "Hi :emoji: @eve")
		check("reactions", string(f.must("eve", http.MethodGet, "/api/v1/channels/design/messages/"+first+"/reactions", "", http.StatusOK)), ":emoji:")
		tool := f.byToken(f.tokens["eve"]).mcp(t)
		ok, out := tool("unread_messages", map[string]any{})
		require.True(t, ok, out)
		check("mcp unread", out, "Hi :emoji: @eve")
		ok, out = tool("history", map[string]any{"channel": "design"})
		require.True(t, ok, out)
		check("mcp history", out, "Hi :emoji: @eve")
		replay := f.dial("eve", "/notifications/subscribe?since=0")
		check("notification", string(f.next(replay, "notification", func(fr wsFrame) bool { return strings.Contains(string(fr.D), "Hi ") }).D), "Hi :emoji: @eve")
		select {
		case body := <-hooks:
			check("webhook", body, ":emoji:")
		case <-time.After(5 * time.Second):
			require.Fail(t, "no webhook")
		}
		require.Contains(t, string(f.next(f.ws["ada"], "message", isMessage).D), "Hi :wave: @eve")

		// eve may still take back a reaction from before the permission went.
		require.NoError(t, f.store.SetUserRole("bob", "no-emoji"))
		f.must("bob", http.MethodDelete, "/api/v1/channels/design/messages/"+first+"/reactions/custom/"+f.syms["cm_wave1"], "", http.StatusOK)
		f.must("bob", http.MethodDelete, "/api/v1/channels/design/messages/"+first+"/reactions/custom/"+f.syms["cm_wave1"], "", http.StatusForbidden)
	})
}

func TestCustomMediaUploadParts(t *testing.T) {
	f := newCMFixture(t, t.TempDir()+"/sharkfin.db")
	type part struct{ name, contentType, value string }
	file := part{"file", "image/webp", string(webptest.Static(t, 16, 16))}
	text := []part{{"scope", "", "CUSTOM_MEDIA_SCOPE_FORT"}, {"kind", "", "CUSTOM_MEDIA_KIND_EMOJI"}, {"name", "", "wave"}, {"alt_text", "", "Hi"}}
	with := func(p ...part) []part { return append(append([]part{}, text...), p...) }
	for name, tc := range map[string]struct {
		parts []part
		code  string
	}{
		"file first":        {append([]part{file}, text...), "INVALID_SCOPE"},
		"text after file":   {append([]part{text[0], text[1], text[2], text[3], file}, part{"team_id", "", ""}), "INVALID_METADATA"},
		"unknown part":      {with(part{"created_by", "", "x"}, file), "INVALID_METADATA"},
		"twice":             {with(text[2], file), "INVALID_METADATA"},
		"two files":         {with(file, file), "INVALID_METADATA"},
		"no file":           {with(), "INVALID_MEDIA"},
		"other type":        {with(part{"file", "image/png", file.value}), "INVALID_MEDIA"},
		"alt text in lines": {[]part{text[0], text[1], text[2], {"alt_text", "", "a\nb"}, file}, "INVALID_METADATA"},
		"ok":                {with(file), ""},
	} {
		t.Run(name, func(t *testing.T) {
			var b bytes.Buffer
			w := multipart.NewWriter(&b)
			for _, p := range tc.parts {
				h := textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name=%q`, p.name)}}
				if p.contentType != "" {
					h = textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name=%q; filename="x"`, p.name)}, "Content-Type": {p.contentType}}
				}
				pw, err := w.CreatePart(h)
				require.NoError(t, err)
				_, err = io.WriteString(pw, p.value)
				require.NoError(t, err)
			}
			require.NoError(t, w.Close())
			resp, body := f.request("mia", http.MethodPost, "/api/v1/custom-media", w.FormDataContentType(), b.Bytes(), nil)
			if tc.code == "" {
				require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
				require.NotContains(t, string(body), "created_by")
				return
			}
			var e struct{ Code string }
			require.NoError(t, json.Unmarshal(body, &e), string(body))
			require.Equal(t, "CUSTOM_MEDIA_ERROR_CODE_"+tc.code, e.Code)
		})
	}
}

func TestCustomMediaPages(t *testing.T) {
	f := newCMFixture(t, t.TempDir()+"/sharkfin.db")
	for _, n := range []string{"aa", "bb", "cc"} {
		f.upload("cm_"+n, "EMOJI", n, "Alt")
	}
	var got []string
	cursor := ""
	for range 2 {
		var page struct {
			Assets     []struct{ Name string }
			NextCursor string `json:"next_cursor"`
		}
		require.NoError(t, json.Unmarshal(f.must("ada", http.MethodGet, "/api/v1/custom-media?limit=2&cursor="+cursor, "", http.StatusOK), &page))
		for _, a := range page.Assets {
			got = append(got, a.Name)
		}
		cursor = page.NextCursor
	}
	require.Equal(t, []string{"cc", "bb", "aa"}, got)
	require.Empty(t, cursor)
	f.must("ada", http.MethodGet, "/api/v1/custom-media?limit=x", "", http.StatusBadRequest)
	f.must("ada", http.MethodGet, "/api/v1/custom-media?kind=x", "", http.StatusBadRequest)
}
