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
	plan, err := buildAskPlan(
		[]string{"A:Beside Send", "Inside a + menu", "x1:Only while typing"},
		[]string{"a=/tmp/a.png", "x1=/tmp/c.png"}, nil, false,
	)
	require.NoError(t, err)
	opts, files, fileFor := plan.options, plan.files, plan.imageFor
	require.Equal(t, "A", opts[0].ID)
	require.Equal(t, "B", opts[1].ID)
	require.Equal(t, "Inside a + menu", opts[1].Label)
	require.Equal(t, "x1", opts[2].ID)
	require.Equal(t, []string{"/tmp/a.png", "/tmp/c.png"}, files)
	require.Equal(t, map[string]int{"A": 0, "x1": 1}, fileFor)

	_, err = buildAskPlan([]string{"only one"}, nil, nil, false)
	require.Error(t, err)
	_, err = buildAskPlan([]string{"A:x", "B:y"}, []string{"C=/tmp/c.png"}, nil, false)
	require.Error(t, err)
	_, err = buildAskPlan([]string{"A:x", "B:y"}, []string{"A=/a", "a=/b"}, nil, false)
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

func TestBuildAskOptionsMedia(t *testing.T) {
	plan, err := buildAskPlan(
		[]string{"A:One", "B:Two", "C:Three"},
		[]string{"A=/tmp/a.png"},
		[]string{"b=/tmp/b.mp4", "/tmp/cut.mp4", "C=/tmp/c.webm"},
		false,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"/tmp/a.png", "/tmp/b.mp4", "/tmp/cut.mp4", "/tmp/c.webm"}, plan.files)
	require.Equal(t, map[string]int{"A": 0}, plan.imageFor)
	require.Equal(t, map[string]int{"B": 1, "C": 3}, plan.mediaFor)
	require.Equal(t, 2, plan.promptMedia)

	// One option is enough with --other.
	_, err = buildAskPlan([]string{"Approve"}, nil, []string{"/tmp/cut.mp4"}, true)
	require.NoError(t, err)
	_, err = buildAskPlan([]string{"Approve"}, nil, nil, false)
	require.Error(t, err)
	// Two prompt-level videos, unknown option, image and video on one option.
	_, err = buildAskPlan([]string{"A:x", "B:y"}, nil, []string{"/a.mp4", "/b.mp4"}, false)
	require.Error(t, err)
	_, err = buildAskPlan([]string{"A:x", "B:y"}, nil, []string{"Z=/a.mp4"}, false)
	require.Error(t, err)
	_, err = buildAskPlan([]string{"A:x", "B:y"}, []string{"A=/a.png"}, []string{"a=/a.mp4"}, false)
	require.Error(t, err)
	_, err = buildAskPlan([]string{"A:x", "B:y"}, nil, []string{"A=/a.mp4", "A=/b.mp4"}, false)
	require.Error(t, err)
}

func TestRunAskSendsOtherLabel(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	opts := &askOptions{options: []string{"A:Approve"}, other: true, otherLabel: "Notes"}
	opts.addr = srv.URL
	opts.format = "line"
	opts.out = &out
	require.NoError(t, runAsk(t.Context(), opts, "design", "Review?"))
	require.Equal(t, "Notes", got["other_label"])
	require.Len(t, got["options"], 1)
	_, hasMedia := got["media"]
	require.False(t, hasMedia)
}

func TestRunAskChecklist(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	// A single item is enough for a checklist.
	opts := &askOptions{options: []string{"A:Tag"}, checklist: true, forWho: []string{"kazw"}}
	opts.addr = srv.URL
	opts.format = "line"
	opts.out = &out
	require.NoError(t, runAsk(t.Context(), opts, "design", "Release"))
	require.Equal(t, true, got["checklist"])
	require.Equal(t, false, got["multi"])
	require.Len(t, got["options"], 1)

	opts.multi = true
	err := runAsk(t.Context(), opts, "design", "Release")
	require.ErrorContains(t, err, "mutually exclusive")

	opts.multi = false
	opts.options = nil
	err = runAsk(t.Context(), opts, "design", "Release")
	require.ErrorContains(t, err, "--option")
}
