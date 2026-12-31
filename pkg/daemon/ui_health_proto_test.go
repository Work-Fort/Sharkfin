// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
)

func getUIHealth(t *testing.T, version string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	registerUIRoutes(mux, "", nil, version)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/ui/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	return rec
}

// TestUIHealthServiceManifestContract pins /ui/health to the
// workfort.common.v1.ServiceManifest snake_case wire shape that Scope and
// Pylon decode.
func TestUIHealthServiceManifestContract(t *testing.T) {
	rec := getUIHealth(t, "v1.2.3")
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	body := rec.Body.Bytes()

	want := `{"name":"sharkfin","label":"Sharkfin","route":"/chat","icon":"message-circle","ws_paths":["/ws","/presence"],"notification_path":"/notifications/subscribe","version":"v1.2.3","status":"ok","notification_sounds":{"critical":"/ui/sounds/critical.wav","default":"/ui/sounds/default.wav","urgent":"/ui/sounds/urgent.wav"},"capabilities":["workfort.policy.v1","workfort.common.v1.delegation","workfort.common.v1.delegation_opt_in"],"capability_base_paths":{"workfort.policy.v1":"/api/v1/policy/shared"}}`
	var got, wantV any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	_ = json.Unmarshal([]byte(want), &wantV)
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(wantV)
	if string(gb) != string(wb) {
		t.Fatalf("health body\n got: %s\nwant: %s", gb, wb)
	}

	// Byte-for-byte the wire.Marshal encoding of the manifest.
	var m commonv1.ServiceManifest
	if err := wire.Unmarshal(body, &m); err != nil {
		t.Fatalf("wire.Unmarshal: %v", err)
	}
	canon, err := wire.Marshal(&m)
	if err != nil {
		t.Fatal(err)
	}
	if string(canon) != string(trimNL(body)) {
		t.Fatalf("body is not wire.Marshal output\n got: %s\nwant: %s", body, canon)
	}
	if m.GetName() != "sharkfin" || m.GetLabel() != "Sharkfin" || m.GetRoute() != "/chat" || m.GetIcon() != "message-circle" ||
		m.GetStatus() != "ok" || m.GetNotificationPath() != "/notifications/subscribe" ||
		m.GetVersion() != "v1.2.3" || len(m.GetWsPaths()) != 2 {
		t.Fatalf("unexpected manifest: %v", &m)
	}
	if m.UiHash != nil || m.Metadata != nil || m.SetupMode || m.AdminOnly || m.Display != "" {
		t.Fatalf("unexpected optional fields set: %v", &m)
	}
	sounds := m.GetNotificationSounds()
	if len(sounds) != 3 || sounds["critical"] != "/ui/sounds/critical.wav" || sounds["default"] != "/ui/sounds/default.wav" || sounds["urgent"] != "/ui/sounds/urgent.wav" {
		t.Fatalf("notification_sounds = %v", sounds)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(body, &raw)
	if _, ok := raw["notificationSounds"]; ok {
		t.Fatalf("notification_sounds must be snake_case: %s", body)
	}
}

func TestUIHealthOmitsEmptyVersionAndHash(t *testing.T) {
	rec := getUIHealth(t, "")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "ui_hash", "metadata", "setup_mode", "admin_only", "display", "wsPaths", "notificationPath", "uiHash"} {
		if _, ok := raw[k]; ok {
			t.Errorf("key %q must be omitted, body: %s", k, rec.Body.String())
		}
	}
	for _, k := range []string{"status", "name", "label", "route", "icon", "ws_paths", "notification_path", "notification_sounds"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("key %q missing, body: %s", k, rec.Body.String())
		}
	}
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}
