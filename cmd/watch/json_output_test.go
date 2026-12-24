// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// commonV1Frame is a message notification as the server sends it.
func commonV1Frame(t *testing.T) string {
	t.Helper()
	md, err := structpb.NewStruct(map[string]any{
		"seq": 42,
		"attachments": []any{map[string]any{
			"id": "att_1", "filename": "shot.png", "content_type": "image/png", "size_bytes": 1024,
		}},
	})
	require.NoError(t, err)
	raw, err := wire.Marshal(&commonv1.Notification{
		Id:          "1234",
		Channel:     "general",
		ChannelUuid: "7f0c2d52-6a0e-4c0b-9a3e-2f4f1f6f0a11",
		ChannelType: "channel",
		From:        "alice",
		FromType:    "user",
		Title:       "New message in #general",
		Body:        "Build is green",
		Urgency:     "passive",
		Route:       "/chat?channel=7f0c2d52-6a0e-4c0b-9a3e-2f4f1f6f0a11&seq=42",
		SentAt:      timestamppb.New(time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)),
		Sound:       proto.String("default"),
		Metadata:    md,
	})
	require.NoError(t, err)
	return string(raw)
}

// TestWatchJSONOutputContract pins the lines of `sharkfin watch --format json`.
//
// Other projects parse this output (Adjutant's runner, for example). Any change
// to a name, type or place checked here MUST be announced in #workfort before
// it is merged. In v0.82.0 id became a string and seq moved to metadata without
// notice, and running workers lost their mentions and DMs for three days.
func TestWatchJSONOutputContract(t *testing.T) {
	out, _ := runOnce(t, "", "json", nil, commonV1Frame(t))
	require.Equal(t, 1, strings.Count(out, "\n"), "one line per notification: %q", out)

	// Decoded into any, a JSON string is a string and a JSON number a float64,
	// so these also check the types.
	var line map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &line))
	for name, want := range map[string]any{
		"id":           "1234",
		"channel":      "general",
		"channel_type": "channel",
		"from":         "alice",
		"body":         "Build is green",
		"sent_at":      "2026-12-24T06:00:00Z",
	} {
		require.Equal(t, want, line[name], "%s in %s", name, out)
	}
	require.NotContains(t, line, "seq", "seq belongs in metadata")
	require.NotContains(t, line, "attachments", "attachments belong in metadata")

	md, ok := line["metadata"].(map[string]any)
	require.True(t, ok, "metadata must be an object: %s", out)
	require.Equal(t, float64(42), md["seq"])
	require.Equal(t, []any{map[string]any{
		"id": "att_1", "filename": "shot.png", "content_type": "image/png", "size_bytes": float64(1024),
	}}, md["attachments"])
}

// TestWatchJSONOutputDocumented checks that the documented example is a line
// watch really prints, and that the help, README and skill all show it.
func TestWatchJSONOutputDocumented(t *testing.T) {
	out, _ := runOnce(t, "", "json", nil, commonV1Frame(t))
	require.JSONEq(t, out, jsonLineExample)

	docs := map[string]string{"help": NewWatchCmd().Long}
	for name, path := range map[string]string{
		"README": "../../README.md",
		"skill":  "../skills/skills/sharkfin-agent-quickstart.md",
	} {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		docs[name] = string(raw)
	}
	for name, doc := range docs {
		require.Contains(t, doc, jsonLineExample, name)
		require.Contains(t, strings.Join(strings.Fields(doc), " "), "ignore fields you don't know", name)
	}
}
