// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const setupGrantsPath = "/api/v1/policy/setup-grants"

// Setup grants let a service act for people in teams that Hive created after a
// policy administrator opted in. The contract is
// workfort/common/v1/delegation_opt_in.proto. All calls need the capability
// sharkfin:policy:admin.

// States of a SetupGrantRule and of a SetupGrant. Treat others as granting nothing.
const (
	SetupGrantRuleEnabled   = "SETUP_GRANT_RULE_STATE_ENABLED"
	SetupGrantRuleDisabled  = "SETUP_GRANT_RULE_STATE_DISABLED"
	SetupGrantRuleSuspended = "SETUP_GRANT_RULE_STATE_SUSPENDED"
	SetupGrantActive        = "SETUP_GRANT_STATE_ACTIVE"
	SetupGrantRevoked       = "SETUP_GRANT_STATE_REVOKED"
)

// SetupGrantActor is the administrator who made a change.
type SetupGrantActor struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Kind     string `json:"kind"`
}

// SetupGrantCutoff is the point in Hive's team history after which teams count as new.
type SetupGrantCutoff struct {
	DirectoryEpoch string `json:"directory_epoch"`
	OptInAfterSeq  uint64 `json:"opt_in_after_seq,string"`
	CutoffDigest   string `json:"cutoff_digest"`
}

// SetupGrantRule is the opt-in for one operation of one calling service.
type SetupGrantRule struct {
	ServicePrincipal string           `json:"service_principal"`
	Operation        string           `json:"operation"`
	State            string           `json:"state"`
	Cutoff           SetupGrantCutoff `json:"cutoff"`
	// SuspensionReason is set only when the server suspended the rule.
	SuspensionReason string `json:"suspension_reason"`
	Revision         int64  `json:"revision,string"`
	// UpdatedBy is nil when the server suspended the rule.
	UpdatedBy *SetupGrantActor `json:"updated_by"`
	UpdatedAt time.Time        `json:"updated_at"`
	// ActiveGrantCount counts the grants that work now, whatever the state.
	ActiveGrantCount int `json:"active_grant_count"`
}

// SetupGrantRules are rules with the revision they belong to.
type SetupGrantRules struct {
	Rules []SetupGrantRule `json:"rules"`
	// Operations are all that can be enabled. Only ListSetupGrantRules sets it.
	Operations []string `json:"operations"`
	Revision   int64    `json:"revision,string"`
}

// SetupGrant is a permission that a rule issued for one team.
type SetupGrant struct {
	ServicePrincipal string           `json:"service_principal"`
	Operation        string           `json:"operation"`
	TeamID           string           `json:"team_id"`
	State            string           `json:"state"`
	RuleRevision     int64            `json:"rule_revision,string"`
	IssuedAt         time.Time        `json:"issued_at"`
	RevokedAt        *time.Time       `json:"revoked_at"`
	RevokedBy        *SetupGrantActor `json:"revoked_by"`
}

// SetupGrantPage is one page of grants.
type SetupGrantPage struct {
	Grants        []SetupGrant `json:"grants"`
	NextPageToken string       `json:"next_page_token"`
}

// SetupGrantsChange enables or disables operations of one service, all or none.
type SetupGrantsChange struct {
	// IdempotencyKey makes it safe to repeat the same request.
	IdempotencyKey   string
	ServicePrincipal string
	Operations       []string
	// BaseRevision is the revision the administrator saw. Enabling needs it.
	BaseRevision *int64
	Note         string
}

func (c SetupGrantsChange) body() map[string]any {
	b := map[string]any{"idempotency_key": c.IdempotencyKey, "service_principal": c.ServicePrincipal, "operations": c.Operations}
	if c.BaseRevision != nil {
		b["base_revision"] = strconv.FormatInt(*c.BaseRevision, 10)
	}
	if c.Note != "" {
		b["note"] = c.Note
	}
	return b
}

// SetupGrantsQuery selects grants. Empty fields match everything.
type SetupGrantsQuery struct {
	ServicePrincipal, Operation, TeamID string
	IncludeRevoked                      bool
	Limit                               int
	PageToken                           string
}

// ListSetupGrantRules returns every rule that was ever enabled.
func (c *RESTClient) ListSetupGrantRules(ctx context.Context) (*SetupGrantRules, error) {
	var out SetupGrantRules
	if _, err := c.transport.do(ctx, http.MethodGet, setupGrantsPath+"/rules", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EnableSetupGrants turns operations on. Teams that Hive creates from now on get
// a grant at their first call. The error wraps ErrConflict when BaseRevision is
// no longer the current one.
func (c *RESTClient) EnableSetupGrants(ctx context.Context, change SetupGrantsChange) (*SetupGrantRules, error) {
	return c.changeSetupGrants(ctx, "enable", change)
}

// DisableSetupGrants stops new grants. Issued ones keep working until revoked.
func (c *RESTClient) DisableSetupGrants(ctx context.Context, change SetupGrantsChange) (*SetupGrantRules, error) {
	return c.changeSetupGrants(ctx, "disable", change)
}

func (c *RESTClient) changeSetupGrants(ctx context.Context, what string, change SetupGrantsChange) (*SetupGrantRules, error) {
	var out SetupGrantRules
	if _, err := c.transport.do(ctx, http.MethodPost, setupGrantsPath+"/rules/"+what, change.body(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListSetupGrants returns one page of issued grants.
func (c *RESTClient) ListSetupGrants(ctx context.Context, query SetupGrantsQuery) (*SetupGrantPage, error) {
	q := url.Values{}
	for k, v := range map[string]string{
		"service_principal": query.ServicePrincipal, "operation": query.Operation, "team_id": query.TeamID, "page_token": query.PageToken,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if query.IncludeRevoked {
		q.Set("include_revoked", "true")
	}
	if query.Limit > 0 {
		q.Set("limit", strconv.Itoa(query.Limit))
	}
	path := setupGrantsPath + "/grants"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out SetupGrantPage
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeSetupGrant revokes one grant for good. The error wraps ErrNotFound when
// no such grant was issued.
func (c *RESTClient) RevokeSetupGrant(ctx context.Context, servicePrincipal, operation, teamID, note string) (*SetupGrant, error) {
	body := map[string]any{"service_principal": servicePrincipal, "operation": operation, "team_id": teamID}
	if note != "" {
		body["note"] = note
	}
	var out struct {
		Grant SetupGrant `json:"grant"`
	}
	if _, err := c.transport.do(ctx, http.MethodPost, setupGrantsPath+"/grants/revoke", body, &out); err != nil {
		return nil, err
	}
	return &out.Grant, nil
}

// SetupGrantsRevocation names the grants to revoke together. Set exactly one of
// TeamIDs and AllTeams.
type SetupGrantsRevocation struct {
	ServicePrincipal string
	Operations       []string
	TeamIDs          []string
	AllTeams         bool
	Note             string
}

// BulkRevokeSetupGrants revokes the matching grants for good and returns how many
// it revoked. It changes no rule, so disable those first to end all grants.
func (c *RESTClient) BulkRevokeSetupGrants(ctx context.Context, r SetupGrantsRevocation) (int, error) {
	body := map[string]any{"service_principal": r.ServicePrincipal, "operations": r.Operations}
	if len(r.TeamIDs) > 0 {
		body["team_ids"] = r.TeamIDs
	}
	if r.AllTeams {
		body["all_teams"] = true
	}
	if r.Note != "" {
		body["note"] = r.Note
	}
	var out struct {
		RevokedCount int `json:"revoked_count"`
	}
	_, err := c.transport.do(ctx, http.MethodPost, setupGrantsPath+"/grants/bulk-revoke", body, &out)
	return out.RevokedCount, err
}
