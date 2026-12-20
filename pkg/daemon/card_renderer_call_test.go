// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const rendererCall = `[{"version":"1.0","callRendererFunction":{"functionCallId":"call-1","callFunction":{"@call":"openUrl","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","args":{"url":"https://example.com"}}}}]`

func TestCardUpdate_RendererCallIsAnsweredWithInvalidFunctionCall(t *testing.T) {
	c := newUpdFx(t)
	code, out := c.update(c.asker, rendererCall, nil)
	require.Equal(t, http.StatusOK, code, out)
	resp, err := json.Marshal(out["renderer_function_response"])
	require.NoError(t, err)
	require.NoError(t, a2uicard.ValidateRendererMessage(resp), string(resp))
	require.Contains(t, string(resp), `"functionCallId":"call-1"`)
	require.Contains(t, string(resp), "INVALID_FUNCTION_CALL")
	// It stores no revision and changes nothing on the card.
	require.EqualValues(t, 1, out["revision"])
	latest, err := c.store.GetCardRevision(c.id, 0)
	require.NoError(t, err)
	require.Equal(t, 1, latest.Revision)
}

func TestCardUpdate_RendererCallSendsNothingToViewers(t *testing.T) {
	c := newUpdFx(t)
	msgs, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	code, _ := c.update(c.asker, rendererCall, nil)
	require.Equal(t, http.StatusOK, code)
	after, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	require.Len(t, after, len(msgs))
	m := mustMessage(t, c.store, c.id)
	require.NotContains(t, *m.Metadata, domain.CardUpdatedAtKey)
}

func TestCardUpdate_RendererCallOnlyFromTheSenderAndRefusedWhenBroken(t *testing.T) {
	c := newUpdFx(t)
	code, _ := c.update(c.bob, rendererCall, nil)
	require.Equal(t, http.StatusForbidden, code)
	for _, bad := range []string{
		`[{"version":"1.0","callRendererFunction":{"functionCallId":"x"}}]`,
		strings.Replace(rendererCall, "]", `,`+updTextLabel[1:], 1),
	} {
		code, out := c.update(c.asker, bad, nil)
		require.Equal(t, http.StatusBadRequest, code, out)
	}
}

func TestCardUpdate_RendererCallCountsTowardsTheUpdateLimit(t *testing.T) {
	c := newUpdFx(t)
	cardUpdateLimiter = newActionLimiter(3, 60_000_000_000)
	t.Cleanup(func() { cardUpdateLimiter = newActionLimiter(60, 60_000_000_000) })
	for i := 0; i < 3; i++ {
		code, out := c.update(c.asker, rendererCall, nil)
		require.Equal(t, http.StatusOK, code, out)
	}
	code, _ := c.update(c.asker, rendererCall, nil)
	require.Equal(t, http.StatusTooManyRequests, code)
}

func TestCardSend_RendererCallAndAgentCallsStayRefused(t *testing.T) {
	c := newUpdFx(t)
	for _, m := range []string{
		rendererCall,
		`[{"version":"1.0","callAgentFunction":{"surfaceId":"main","functionCallId":"a","callFunction":{"@call":"f"}}}]`,
	} {
		b, _ := json.Marshal(map[string]any{"body": "x", "a2ui": json.RawMessage(m)})
		rec := c.doReq(c.asker, http.MethodPost, "/api/v1/channels/design/messages", string(b))
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	b, _ := json.Marshal(map[string]any{"a2ui": json.RawMessage(`[{"version":"1.0","callAgentFunction":{"surfaceId":"main","functionCallId":"a","callFunction":{"@call":"f"}}}]`)})
	code, out := c.update(c.asker, string(b[len(`{"a2ui":`):len(b)-1]), nil)
	require.Equal(t, http.StatusBadRequest, code)
	require.Contains(t, out["errors"].([]any)[0].(map[string]any)["message"], "card update")
}

// An empty time is left out of the REST answer, not shown as the year 1.
func TestCardUpdate_RendererCallAnswerHasNoUpdatedAt(t *testing.T) {
	c := newUpdFx(t)
	code, out := c.update(c.asker, rendererCall, nil)
	require.Equal(t, http.StatusOK, code, out)
	require.NotContains(t, out, "updated_at")
	raw, _ := json.Marshal(out)
	require.NotContains(t, string(raw), "0001-01-01")
}

func TestCardUpdate_RealUpdateAnswerHasUpdatedAt(t *testing.T) {
	c := newUpdFx(t)
	code, out := c.update(c.asker, updTextLabel, nil)
	require.Equal(t, http.StatusOK, code, out)
	require.NotEmpty(t, out["updated_at"])
	require.NotContains(t, out["updated_at"], "0001-01-01")
}
