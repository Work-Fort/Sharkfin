// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"time"
)

// Setup grants let a service act for people in teams that Hive created after an
// administrator opted in, by the contract in
// workfort/common/v1/delegation_opt_in.proto.

// States of a SetupGrantRule.
const (
	SetupRuleEnabled   = "enabled"
	SetupRuleDisabled  = "disabled"
	SetupRuleSuspended = "suspended"
)

// States of a SetupGrant. Revoked is final.
const (
	SetupGrantActive  = "active"
	SetupGrantRevoked = "revoked"
)

// Why a rule was suspended.
const (
	SuspendedEpochChanged     = "epoch_changed"
	SuspendedHistoryRegressed = "history_regressed"
	SuspendedHistoryMismatch  = "history_mismatch"
)

var (
	// ErrSetupRevisionStale means that the rules changed since the given revision.
	ErrSetupRevisionStale = errors.New("the setup grant rules have changed since")
	// ErrSetupKeyConflict means that the idempotency key was used for another request.
	ErrSetupKeyConflict = errors.New("the idempotency key was used for a different request")
	// ErrSetupGrantNotFound means that no such grant was ever issued.
	ErrSetupGrantNotFound = errors.New("setup grant not found")
)

// SetupGrantActor is the administrator who made a change, as they were then.
type SetupGrantActor struct {
	ID       string
	Username string
	Kind     string
}

// SetupGrantCutoff is the point in Hive's team history after which teams count
// as new.
type SetupGrantCutoff struct {
	DirectoryEpoch string
	OptInAfterSeq  int64
	CutoffDigest   string
}

// SetupGrantRule is the opt-in for one operation of one calling service.
type SetupGrantRule struct {
	ServicePrincipal string
	Operation        string
	State            string
	Cutoff           SetupGrantCutoff
	SuspensionReason string
	// Revision last changed this rule.
	Revision int64
	// UpdatedBy is empty when Sharkfin suspended the rule itself.
	UpdatedBy SetupGrantActor
	UpdatedAt time.Time
	// ActiveGrants is read only.
	ActiveGrants int
}

// SetupGrantKey identifies a grant.
type SetupGrantKey struct {
	ServicePrincipal string
	Operation        string
	TeamID           string // Hive team ID, literal
}

// SetupGrant is a permission that a rule issued.
type SetupGrant struct {
	SetupGrantKey
	State        string
	RuleRevision int64
	IssuedAt     time.Time
	RevokedAt    *time.Time
	RevokedBy    SetupGrantActor
}

// SetupGrantAccess is what decides a delegated call.
type SetupGrantAccess struct {
	// Rule is nil when the operation was never enabled for the service.
	Rule *SetupGrantRule
	// GrantState is that of the grant for the team, "" when none was issued.
	GrantState string
	// AnyActive: the service has an active grant for the operation in some team.
	AnyActive bool
}

// SetupGrantChange turns operations of one service on or off, all or none.
type SetupGrantChange struct {
	Admin            SetupGrantActor
	Key, RequestHash string
	ServicePrincipal string
	Operations       []string
	// BaseRevision is the revision the administrator saw; nil skips the check.
	BaseRevision *int64
	Enable       bool
	// Cutoff is for the operations that Enable turns on.
	Cutoff *SetupGrantCutoff
	At     time.Time
	// Response encodes the answer, which is saved for a repeated request. It gets
	// the rules in the order of Operations.
	Response func(rules []SetupGrantRule, revision int64) (string, error)
}

// SetupGrantFilter selects grants. Empty fields match everything.
type SetupGrantFilter struct {
	SetupGrantKey
	IncludeRevoked bool
	// After is the last grant of the previous page.
	After *SetupGrantKey
	Limit int // 0 for all
}

// SetupGrantRevocation revokes the active grants of one service that match.
type SetupGrantRevocation struct {
	ServicePrincipal string
	Operations       []string
	TeamIDs          []string
	AllTeams         bool // instead of TeamIDs
	By               SetupGrantActor
	At               time.Time
}
