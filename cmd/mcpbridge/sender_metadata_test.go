// SPDX-License-Identifier: Apache-2.0
package mcpbridge

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func toolCall(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	require.NoError(t, err)
	return string(b)
}

// argsOf returns params.arguments of a tools/call line.
func argsOf(t *testing.T, line string) map[string]any {
	t.Helper()
	var req struct {
		JSONRPC string `json:"jsonrpc"`
		ID      any    `json:"id"`
		Method  string `json:"method"`
		Params  struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal([]byte(line), &req))
	require.Equal(t, "2.0", req.JSONRPC)
	require.Equal(t, float64(7), req.ID)
	require.Equal(t, "tools/call", req.Method)
	return req.Params.Arguments
}

var workerMeta = domain.IdentityMetadata{"model": "m1", "harness": "claude-code"}

func TestInjectSendMessageWithoutMetadata(t *testing.T) {
	out := injectSenderMetadata(toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi"}), workerMeta)
	args := argsOf(t, out)
	require.Equal(t, "hi", args["message"])
	require.JSONEq(t, `{"sender_metadata":{"model":"m1","harness":"claude-code"}}`, args["metadata"].(string))

	out = injectSenderMetadata(toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi", "metadata": " "}), workerMeta)
	require.JSONEq(t, `{"sender_metadata":{"model":"m1","harness":"claude-code"}}`, argsOf(t, out)["metadata"].(string))
}

func TestInjectSendMessageMergesExistingMetadata(t *testing.T) {
	out := injectSenderMetadata(toolCall(t, "send_message", map[string]any{
		"channel": "dev", "message": "hi", "metadata": `{"source":"ci","n":{"k":[1]}}`,
	}), workerMeta)
	require.JSONEq(t, `{"source":"ci","n":{"k":[1]},"sender_metadata":{"model":"m1","harness":"claude-code"}}`, argsOf(t, out)["metadata"].(string))
}

func TestInjectLeavesExplicitOrMalformedAlone(t *testing.T) {
	for _, line := range []string{
		toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi", "metadata": `{"sender_metadata":{"model":"mine"}}`}),
		toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi", "metadata": `not json`}),
		toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi", "metadata": `[1]`}),
		toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi", "metadata": 5}),
		toolCall(t, "ask", map[string]any{"channel": "dev", "question": "q", "sender_metadata": `{"model":"mine"}`}),
		toolCall(t, "history", map[string]any{"channel": "dev"}),
		toolCall(t, "wait_for_messages", map[string]any{}),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_message","arguments":{}}}]`,
		`garbage`,
	} {
		require.Equal(t, line, injectSenderMetadata(line, workerMeta), line)
	}
	// Nothing to inject: untouched.
	line := toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi"})
	require.Equal(t, line, injectSenderMetadata(line, nil))
}

func TestInjectAsk(t *testing.T) {
	out := injectSenderMetadata(toolCall(t, "ask", map[string]any{"channel": "dev", "question": "q", "options": []any{"A", "B"}}), workerMeta)
	args := argsOf(t, out)
	require.Equal(t, []any{"A", "B"}, args["options"])
	require.JSONEq(t, `{"model":"m1","harness":"claude-code"}`, args["sender_metadata"].(string))

	out = injectSenderMetadata(toolCall(t, "ask", map[string]any{"channel": "dev", "question": "q", "sender_metadata": ""}), workerMeta)
	require.JSONEq(t, `{"model":"m1","harness":"claude-code"}`, argsOf(t, out)["sender_metadata"].(string))
}

// The bridge re-reads SHARKFIN_SENDER_METADATA_FILE before every call.
func TestProcessStdinRereadsSenderMetadataFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sender.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"model":"m1"}`), 0o600))
	t.Setenv("SHARKFIN_SENDER_METADATA", "")
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", path)

	received := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":7,"result":{}}`))
	}))
	defer srv.Close()

	pr, pw := io.Pipe()
	var stdout, stderr bytes.Buffer
	b := &bridge{client: srv.Client(), mcpURL: srv.URL, stdin: pr, stdout: &stdout, stderr: &stderr}
	done := make(chan error, 1)
	go func() { done <- b.processStdin() }()

	next := func() map[string]any {
		select {
		case line := <-received:
			return argsOf(t, line)
		case <-time.After(5 * time.Second):
			t.Fatal("no request forwarded")
			return nil
		}
	}

	_, err := io.WriteString(pw, toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "one"})+"\n")
	require.NoError(t, err)
	require.JSONEq(t, `{"sender_metadata":{"model":"m1"}}`, next()["metadata"].(string))

	require.NoError(t, os.WriteFile(path, []byte(`{"model":"m2"}`), 0o600))
	_, err = io.WriteString(pw, toolCall(t, "ask", map[string]any{"channel": "dev", "question": "q"})+"\n")
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"m2"}`, next()["sender_metadata"].(string))

	require.NoError(t, os.Remove(path))
	_, err = io.WriteString(pw, toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "three"})+"\n")
	require.NoError(t, err)
	require.NotContains(t, next(), "metadata")

	require.NoError(t, pw.Close())
	require.NoError(t, <-done)
	require.Empty(t, stderr.String())
	require.Contains(t, stdout.String(), `"id":7`)
}

func TestSenderMetadataFileWithAccount(t *testing.T) {
	const meta = `{"account":"claude-work","profile_revision":"13"}`
	path := filepath.Join(t.TempDir(), "sender.json")
	require.NoError(t, os.WriteFile(path, []byte(meta), 0o600))
	t.Setenv("SHARKFIN_SENDER_METADATA", "")
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", path)
	var stderr bytes.Buffer
	b := &bridge{stderr: &stderr}

	args := argsOf(t, b.withSenderMetadata(toolCall(t, "send_message", map[string]any{"channel": "dev", "message": "hi"})))
	require.Empty(t, stderr.String())
	require.JSONEq(t, `{"sender_metadata":`+meta+`}`, args["metadata"].(string))
	args = argsOf(t, b.withSenderMetadata(toolCall(t, "ask", map[string]any{"channel": "dev", "question": "q"})))
	require.JSONEq(t, meta, args["sender_metadata"].(string))
}

// Card answers and checklist ticks carry the record like ask does.
func TestInjectCardAnswers(t *testing.T) {
	const meta = `{"account":"claude-work","profile_revision":"13"}`
	t.Setenv("SHARKFIN_SENDER_METADATA", meta)
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", "")
	var stderr bytes.Buffer
	b := &bridge{stderr: &stderr}
	for name, args := range map[string]map[string]any{
		"a2ui_respond":          {"channel": "dev", "seq": 4, "choices": []any{"A"}},
		"a2ui_checklist_toggle": {"message_id": 9, "item_id": "A", "checked": true},
	} {
		t.Run(name, func(t *testing.T) {
			got := argsOf(t, b.withSenderMetadata(toolCall(t, name, args)))
			require.Contains(t, got, "sender_metadata")
			require.JSONEq(t, meta, got["sender_metadata"].(string))
			require.Len(t, got, len(args)+1, "the other arguments are kept")

			args["sender_metadata"] = `{"account":"mine"}`
			line := toolCall(t, name, args)
			require.Equal(t, line, b.withSenderMetadata(line), "a record already there is kept")
		})
	}
	require.Empty(t, stderr.String())
}
