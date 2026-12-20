// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const cliCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"hi"}]}}]`

func TestRunSendA2UIFromFile(t *testing.T) {
	var got map[string]any
	srv := replyToServer(t, &got)
	f := filepath.Join(t.TempDir(), "card.json")
	require.NoError(t, os.WriteFile(f, []byte(cliCard), 0o600))
	opts := &sendOptions{addr: srv.URL, format: "line", out: &bytes.Buffer{}, errOut: io.Discard, a2ui: f}
	require.NoError(t, runSend(t.Context(), opts, "design", "hello"))
	arr, ok := got["a2ui"].([]any)
	require.True(t, ok, "a2ui must be sent as a JSON array: %v", got["a2ui"])
	require.Len(t, arr, 1)
}

func TestRunSendA2UIFromStdinAndLines(t *testing.T) {
	var got map[string]any
	srv := replyToServer(t, &got)
	line := strings.TrimSuffix(strings.TrimPrefix(cliCard, "["), "]")
	opts := &sendOptions{addr: srv.URL, format: "line", out: &bytes.Buffer{}, errOut: io.Discard, a2ui: "-", stdin: strings.NewReader(line + "\n")}
	require.NoError(t, runSend(t.Context(), opts, "design", "hello"))
	require.Len(t, got["a2ui"], 1)
}

func TestRunSendA2UIRequiresText(t *testing.T) {
	opts := &sendOptions{addr: "http://127.0.0.1:1", format: "line", out: io.Discard, errOut: io.Discard, a2ui: "x.json"}
	require.ErrorContains(t, runSend(t.Context(), opts, "design", " "), "plain text")
}

func TestRunSendA2UIBadFile(t *testing.T) {
	opts := &sendOptions{addr: "http://127.0.0.1:1", format: "line", out: io.Discard, errOut: io.Discard, a2ui: "/nonexistent/card.json"}
	require.ErrorContains(t, runSend(t.Context(), opts, "design", "hi"), "--a2ui")
}

func TestA2UIFlagRegistered(t *testing.T) {
	require.NotNil(t, NewSendCmd().Flags().Lookup("a2ui"))
}
