// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// errUseFenced is what the triggers of migration 054 answer to anything new in
// a channel that a conditional archive closed.
const errUseFenced = "channel is fenced"

// channelUseError makes a refusal by those triggers an ErrChannelArchived.
func channelUseError(err error) error {
	if err != nil && strings.Contains(err.Error(), errUseFenced) {
		return fmt.Errorf("%w (%w)", domain.ErrChannelArchived, err)
	}
	return err
}

type rowQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

func getProvisionRecord(q rowQueryer, k domain.ProvisionKey) (*domain.ProvisionRecord, error) {
	var r domain.ProvisionRecord
	err := q.QueryRow(`
		SELECT request_hash, status, resource_uuid, create_revision, response_json FROM channel_provisionings
		WHERE caller_id = $1 AND actor_issuer = $2 AND actor_subject = $3 AND team_id = $4 AND operation = $5 AND idempotency_key = $6
	`, k.CallerID, k.ActorIssuer, k.ActorSubject, k.TeamID, k.Operation, k.Key).
		Scan(&r.RequestHash, &r.Status, &r.ResourceUUID, &r.CreateRevision, &r.ResponseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get provisioning record: %w", err)
	}
	return &r, nil
}

// lockProvisionKey makes requests with the same key wait for each other until tx
// ends, so that the second one finds the record of the first.
func lockProvisionKey(tx *sql.Tx, k domain.ProvisionKey) error {
	id := strings.Join([]string{k.CallerID, k.ActorIssuer, k.ActorSubject, k.TeamID, k.Operation, k.Key}, "\x1f")
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", id); err != nil {
		return fmt.Errorf("lock provisioning key: %w", err)
	}
	return nil
}

func insertProvisionRecord(tx *sql.Tx, k domain.ProvisionKey, r domain.ProvisionRecord) error {
	if _, err := tx.Exec(`
		INSERT INTO channel_provisionings (caller_id, actor_issuer, actor_subject, team_id, operation, idempotency_key,
			request_hash, status, resource_uuid, create_revision, response_json)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`, k.CallerID, k.ActorIssuer, k.ActorSubject, k.TeamID, k.Operation, k.Key,
		r.RequestHash, r.Status, r.ResourceUUID, r.CreateRevision, r.ResponseJSON); err != nil {
		return fmt.Errorf("store provisioning record: %w", err)
	}
	return nil
}

// GetProvisionRecord returns the outcome stored under key, or nil.
func (s *Store) GetProvisionRecord(key domain.ProvisionKey) (*domain.ProvisionRecord, error) {
	return getProvisionRecord(s.db, key)
}

// ProvisionChannel creates a channel and stores its answer in one transaction.
func (s *Store) ProvisionChannel(in domain.NewProvisionedChannel) (*domain.ProvisionRecord, *domain.Channel, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	if err := lockProvisionKey(tx, in.Key); err != nil {
		return nil, nil, err
	}
	if prior, err := getProvisionRecord(tx, in.Key); err != nil {
		return nil, nil, err
	} else if prior != nil {
		if prior.RequestHash != in.RequestHash {
			return nil, nil, domain.ErrProvisionConflict
		}
		return prior, nil, nil
	}

	if err := rejectAliasName(tx, in.Name); err != nil {
		return nil, nil, err
	}
	var id int64
	err = tx.QueryRow(`
		INSERT INTO channels (uuid, name, display_name, public, type, team_id, audience_mode, audience_team_id, project_id, created_by)
		VALUES ($1, $2, $3, $4, 'channel', NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''), NULLIF($8, ''), $9) RETURNING id
	`, uuid.New().String(), in.Name, in.DisplayName, in.Access.Public, in.GroupTeamID, in.Access.Audience, in.Access.TeamID, in.ProjectID, in.CreatorID).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "unique") {
			return nil, nil, fmt.Errorf("%w: %s", domain.ErrChannelExists, in.Name)
		}
		return nil, nil, fmt.Errorf("insert channel: %w", err)
	}

	members := append([]string{in.CreatorID}, in.MemberIDs...)
	for _, a := range in.Agents {
		agentID, err := ensureAgentIdentity(tx, a)
		if err != nil {
			return nil, nil, err
		}
		members = append(members, agentID)
	}
	for _, m := range members {
		if _, err := tx.Exec("INSERT INTO channel_members (channel_id, identity_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", id, m); err != nil {
			return nil, nil, fmt.Errorf("insert member %s: %w", m, err)
		}
	}
	// Its first members are not a use. From here on nothing clears the mark.
	if _, err := tx.Exec("UPDATE channels SET ever_used = FALSE WHERE id = $1", id); err != nil {
		return nil, nil, fmt.Errorf("reset channel use: %w", err)
	}

	ch, err := scanChannel(tx.QueryRow(
		"SELECT "+channelSelectCols+" FROM channels c LEFT JOIN channels p ON c.parent_id = p.id WHERE c.id = $1", id).Scan)
	if err != nil {
		return nil, nil, fmt.Errorf("get channel: %w", err)
	}
	rec := domain.ProvisionRecord{RequestHash: in.RequestHash, ResourceUUID: ch.UUID, CreateRevision: ch.Revision}
	if rec.Status, rec.ResponseJSON, err = in.Response(&ch); err != nil {
		return nil, nil, fmt.Errorf("encode answer: %w", err)
	}
	if err := insertProvisionRecord(tx, in.Key, rec); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit: %w", err)
	}
	return &rec, &ch, nil
}

// ensureAgentIdentity returns the identity ID of an agent, storing the identity
// its certificate will sign in to when there is none.
func ensureAgentIdentity(tx *sql.Tx, a domain.NewAgentIdentity) (string, error) {
	if _, err := tx.Exec(`
		INSERT INTO identities (id, auth_id, username, display_name, type, role) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT DO NOTHING
	`, uuid.New().String(), domain.AuthIDPrefixMTLS+a.Username, a.Username, a.DisplayName, domain.IdentityTypeAgent, domain.RoleAgent); err != nil {
		return "", fmt.Errorf("insert agent %s: %w", a.Username, err)
	}
	var id, kind string
	if err := tx.QueryRow("SELECT id, type FROM identities WHERE username = $1", a.Username).Scan(&id, &kind); err != nil {
		return "", fmt.Errorf("get agent %s: %w", a.Username, err)
	}
	if kind == domain.IdentityTypeUser {
		return "", fmt.Errorf("%w: %s", domain.ErrIdentityConflict, a.Username)
	}
	return id, nil
}

// ArchiveIfUnused archives a channel that in.CreateKey created if nobody changed
// or used it since, and keeps anything new out of it.
func (s *Store) ArchiveIfUnused(in domain.ConditionalArchive) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	if err := lockProvisionKey(tx, in.Key); err != nil {
		return false, err
	}
	prior, err := getProvisionRecord(tx, in.Key)
	if err != nil {
		return false, err
	}
	if prior != nil && prior.RequestHash != in.RequestHash {
		return false, domain.ErrProvisionConflict
	}

	var id, revision int64
	var used, fenced, archived bool
	err = tx.QueryRow("SELECT id, revision, ever_used, use_fenced, archived_at IS NOT NULL FROM channels WHERE uuid = $1 FOR UPDATE", strings.ToLower(in.ChannelUUID)).
		Scan(&id, &revision, &used, &fenced, &archived)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("get channel: %w", err)
	}
	if prior != nil {
		return archived, nil
	}
	created, rerr := getProvisionRecord(tx, in.CreateKey)
	if rerr != nil {
		return false, rerr
	}
	switch {
	case err != nil || created == nil || !strings.EqualFold(created.ResourceUUID, in.ChannelUUID):
		return false, domain.ErrProvisionChanged
	case archived && fenced && created.CreateRevision == in.Revision:
		// An earlier cleanup did it, under another key.
	case revision != in.Revision:
		return false, domain.ErrProvisionChanged
	case used:
		return false, domain.ErrProvisionInUse
	default:
		if _, err := tx.Exec("UPDATE channels SET archived_at = CURRENT_TIMESTAMP, archived_by = $1, use_fenced = TRUE WHERE id = $2", in.ArchivedBy, id); err != nil {
			return false, fmt.Errorf("archive channel: %w", err)
		}
	}
	if err := insertProvisionRecord(tx, in.Key, domain.ProvisionRecord{
		RequestHash: in.RequestHash, Status: in.Status, ResourceUUID: strings.ToLower(in.ChannelUUID),
		CreateRevision: in.Revision, ResponseJSON: in.Response,
	}); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return archived, nil
}

// SetChannelProvisioning sets the audience and the project of a non-DM channel.
func (s *Store) SetChannelProvisioning(id int64, access domain.ChannelAccess, projectID string) error {
	res, err := s.db.Exec(`UPDATE channels SET public = $1, audience_mode = NULLIF($2, ''), audience_team_id = NULLIF($3, ''), project_id = NULLIF($4, '')
		WHERE id = $5 AND type = 'channel'`, access.Public, access.Audience, access.TeamID, projectID, id)
	if err != nil {
		return fmt.Errorf("set channel provisioning: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set channel provisioning rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}
