// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestRESTClientSetupGrants(t *testing.T) {
	const (
		rule  = `{"service_principal":"flow","operation":"op","state":"SETUP_GRANT_RULE_STATE_ENABLED","cutoff":{"directory_epoch":"e","opt_in_after_seq":"0","cutoff_digest":"d"},"revision":"4","updated_by":{"username":"root"},"updated_at":"2026-12-30T12:00:00Z","active_grant_count":2}`
		grant = `{"service_principal":"flow","operation":"op","team_id":"t1","state":"SETUP_GRANT_STATE_REVOKED","rule_revision":"4","issued_at":"2026-12-30T12:00:00Z","revoked_at":"2026-12-30T13:00:00Z"}`
	)
	var got, body string
	status, answer := 200, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got, body = r.Method+" "+r.URL.RequestURI(), string(raw)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	c, ctx := NewRESTClient(srv.URL, WithAPIKey("tok")), context.Background()
	sent := func(wantCall, wantBody string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if got != wantCall {
			t.Errorf("call %s, want %s", got, wantCall)
		}
		if wantBody == "" {
			return
		}
		var a, b any
		if json.Unmarshal([]byte(body), &a) != nil || json.Unmarshal([]byte(wantBody), &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("body %s, want %s", body, wantBody)
		}
	}

	answer = `{"rules":[` + rule + `],"operations":["op"],"revision":"4"}`
	rules, err := c.ListSetupGrantRules(ctx)
	sent("GET /api/v1/policy/setup-grants/rules", "", err)
	if r := rules.Rules[0]; rules.Revision != 4 || r.Cutoff.OptInAfterSeq != 0 || r.ActiveGrantCount != 2 || r.State != SetupGrantRuleEnabled || r.UpdatedBy.Username != "root" {
		t.Errorf("rules %+v", rules)
	}
	base := int64(0)
	change := SetupGrantsChange{IdempotencyKey: "k", ServicePrincipal: "flow", Operations: []string{"op"}, BaseRevision: &base}
	_, err = c.EnableSetupGrants(ctx, change)
	sent("POST /api/v1/policy/setup-grants/rules/enable", `{"idempotency_key":"k","service_principal":"flow","operations":["op"],"base_revision":"0"}`, err)
	change.BaseRevision, change.Note = nil, "n"
	_, err = c.DisableSetupGrants(ctx, change)
	sent("POST /api/v1/policy/setup-grants/rules/disable", `{"idempotency_key":"k","service_principal":"flow","operations":["op"],"note":"n"}`, err)

	answer = `{"grants":[` + grant + `],"next_page_token":"p2"}`
	page, err := c.ListSetupGrants(ctx, SetupGrantsQuery{TeamID: "t1", IncludeRevoked: true, Limit: 5})
	sent("GET /api/v1/policy/setup-grants/grants?include_revoked=true&limit=5&team_id=t1", "", err)
	if page.NextPageToken != "p2" || page.Grants[0].State != SetupGrantRevoked || page.Grants[0].RevokedAt == nil {
		t.Errorf("page %+v", page)
	}
	answer = `{"grant":` + grant + `}`
	one, err := c.RevokeSetupGrant(ctx, "flow", "op", "t1", "")
	sent("POST /api/v1/policy/setup-grants/grants/revoke", `{"service_principal":"flow","operation":"op","team_id":"t1"}`, err)
	if one.TeamID != "t1" || one.RuleRevision != 4 {
		t.Errorf("grant %+v", one)
	}
	answer = `{"revoked_count":3}`
	n, err := c.BulkRevokeSetupGrants(ctx, SetupGrantsRevocation{ServicePrincipal: "flow", Operations: []string{"op"}, AllTeams: true})
	sent("POST /api/v1/policy/setup-grants/grants/bulk-revoke", `{"service_principal":"flow","operations":["op"],"all_teams":true}`, err)
	if n != 3 {
		t.Errorf("revoked %d", n)
	}

	status, answer = 409, `{"code":"PROVISIONING_ERROR_CODE_POLICY_REVISION_STALE","message":"m"}`
	if _, err := c.EnableSetupGrants(ctx, change); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}
