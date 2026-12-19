// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

func httpGet(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

// TestHealthAndMetrics: /v1/health is unauthenticated JSON on the main
// listener, /metrics is only on the opt-in --metrics-addr listener and counts
// a WS connection.
func TestHealthAndMetrics(t *testing.T) {
	maybeParallel(t)
	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	maddr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d, err := harness.StartDaemon(sharkfinBin, addr, harness.WithMetricsAddr(maddr))
	if err != nil {
		t.Fatal(err)
	}
	defer d.StopFatal(t)

	code, body, hdr := httpGet(t, "http://"+addr+"/v1/health")
	if code != http.StatusOK || hdr.Get("Content-Type") != "application/json" {
		t.Fatalf("/v1/health = %d %q: %s", code, hdr.Get("Content-Type"), body)
	}
	var rep struct {
		Status string                    `json:"status"`
		Checks map[string]map[string]any `json:"checks"`
	}
	if err := json.Unmarshal([]byte(body), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Status != "ok" || rep.Checks["database"]["status"] != "ok" || rep.Checks["websocket"]["status"] != "ok" {
		t.Fatalf("unexpected health report: %s", body)
	}

	if code, _, _ := httpGet(t, "http://"+addr+"/metrics"); code != http.StatusNotFound {
		t.Fatalf("/metrics on the main listener = %d, want 404", code)
	}

	ws, err := harness.NewWSClient(addr, d.SignJWT("uuid-kazw", "kazw", "Kaz", "user"))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	deadline := time.Now().Add(5 * time.Second)
	for {
		code, out, _ := httpGet(t, "http://"+maddr+"/metrics")
		if code == http.StatusOK && strings.Contains(out, "sharkfin_database_up 1") &&
			strings.Contains(out, "sharkfin_build_info{") &&
			strings.Contains(out, `sharkfin_ws_connections{type="user"} 1`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("metrics not as expected (%d):\n%s", code, out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
