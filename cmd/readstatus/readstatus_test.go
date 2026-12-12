// SPDX-License-Identifier: Apache-2.0
package readstatus

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadStatusCommand(t *testing.T) {
	t.Chdir(t.TempDir())

	credDir := t.TempDir()
	credFile := filepath.Join(credDir, "creds")
	require.NoError(t, os.WriteFile(credFile, []byte("sfk_test_token\n"), 0600))

	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"channel":           "sharkfin",
			"channel_uuid":      "550e8400-e29b-41d4-a716-446655440000",
			"latest_message_id": 10,
			"cursors": []map[string]any{
				{
					"username":             "kazw",
					"type":                 "user",
					"last_read_message_id": 8,
					"updated_at":           "2026-12-12T00:10:00Z",
				},
				{
					"username":             "agent-sharkfin",
					"type":                 "agent",
					"last_read_message_id": 10,
					"updated_at":           "2026-12-12T00:11:00Z",
				},
			},
		})
	}))
	defer srv.Close()

	// Human-readable output
	cmd := NewReadStatusCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, cmd.Flags().Set("credentials-file", credFile))
	err := runReadStatus(t.Context(), &options{
		addr:            srv.URL,
		credentialsFile: credFile,
		out:             &out,
	}, "sharkfin")
	require.NoError(t, err)
	require.Equal(t, "Bearer sfk_test_token", gotAuth)
	require.Equal(t, "/api/v1/channels/sharkfin/read-cursors", gotPath)
	require.Contains(t, out.String(), "Channel #sharkfin (latest message id: 10)")
	require.Contains(t, out.String(), "kazw")
	require.Contains(t, out.String(), "behind by 2 msg")
	require.Contains(t, out.String(), "caught up")

	// JSON output
	var jsonOut bytes.Buffer
	err = runReadStatus(t.Context(), &options{
		addr:            srv.URL,
		credentialsFile: credFile,
		jsonOut:         true,
		out:             &jsonOut,
	}, "sharkfin")
	require.NoError(t, err)
	require.Contains(t, jsonOut.String(), `"latest_message_id":10`)
	require.Contains(t, jsonOut.String(), `"username":"kazw"`)
}
