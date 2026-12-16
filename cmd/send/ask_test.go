// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildAskOptions(t *testing.T) {
	opts, files, fileFor, err := buildAskOptions(
		[]string{"A:Beside Send", "Inside a + menu", "x1:Only while typing"},
		[]string{"a=/tmp/a.png", "x1=/tmp/c.png"},
	)
	require.NoError(t, err)
	require.Equal(t, "A", opts[0].ID)
	require.Equal(t, "B", opts[1].ID)
	require.Equal(t, "Inside a + menu", opts[1].Label)
	require.Equal(t, "x1", opts[2].ID)
	require.Equal(t, []string{"/tmp/a.png", "/tmp/c.png"}, files)
	require.Equal(t, map[string]int{"A": 0, "x1": 1}, fileFor)

	_, _, _, err = buildAskOptions([]string{"only one"}, nil)
	require.Error(t, err)
	_, _, _, err = buildAskOptions([]string{"A:x", "B:y"}, []string{"C=/tmp/c.png"})
	require.Error(t, err)
	_, _, _, err = buildAskOptions([]string{"A:x", "B:y"}, []string{"A=/a", "a=/b"})
	require.Error(t, err)
}

func TestRunAskPostsQuestion(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/channels/design/ask", r.URL.Path)
		require.Equal(t, "Bearer sfk_test", r.Header.Get("Authorization"))
		b, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(b, &got))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":9,"seq":4,"channel":"design"}`))
	}))
	defer srv.Close()
	t.Setenv("SHARKFIN_TOKEN", "sfk_test")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out bytes.Buffer
	opts := &askOptions{options: []string{"A:x", "B:y"}, forWho: []string{"kazw"}, other: true}
	opts.addr = srv.URL
	opts.format = "line"
	opts.out = &out
	require.NoError(t, runAsk(t.Context(), opts, "design", "Which?"))
	require.Equal(t, "sent #design#4 (id=9)\n", out.String())
	require.Equal(t, "Which?", got["question"])
	require.Equal(t, []any{"kazw"}, got["for"])
	require.Equal(t, true, got["other"])
	require.Len(t, got["options"], 2)
}
