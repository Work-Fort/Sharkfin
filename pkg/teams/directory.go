// SPDX-License-Identifier: Apache-2.0

// Package teams keeps a local copy of Hive's team directory.
package teams

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	// PollInterval is how often Hive is asked for changes.
	PollInterval = 30 * time.Second
	// MaxAge is how long a snapshot stays usable after Hive last confirmed it.
	MaxAge = 24 * time.Hour
)

// Reasons why teams cannot be used right now.
var (
	ErrDisabled   = errors.New("Hive teams are not configured (--hive-url)")
	ErrNoSnapshot = errors.New("no team list has been received from Hive yet")
	ErrExpired    = errors.New("the team list from Hive is out of date")
)

// Directory answers team questions from the latest snapshot, which it saves in
// the store so it survives restarts and Hive outages. A nil Directory is a
// disabled one.
type Directory struct {
	store   domain.TeamDirectoryStore
	client  *client
	now     func() time.Time
	every   time.Duration
	current atomic.Pointer[index]
	fetchMu sync.Mutex // one request to Hive at a time

	// Outcome of the latest poll, for health reporting.
	pollMu      sync.Mutex
	lastPollAt  time.Time
	lastPollErr error

	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

type index struct {
	snap     domain.TeamSnapshot
	byID     map[string]*domain.Team
	bySlug   map[string]*domain.Team
	byHandle map[string]*domain.Team
	// handles are the owners in byHandle, teams first, each in Hive's order.
	handles []*domain.Team
	// projectTeam maps project IDs to the team that owns them.
	projectTeam map[string]*domain.Team
}

func newIndex(snap domain.TeamSnapshot) *index {
	idx := &index{snap: snap, byID: make(map[string]*domain.Team), bySlug: make(map[string]*domain.Team), byHandle: make(map[string]*domain.Team), projectTeam: make(map[string]*domain.Team)}
	for i := range snap.Teams {
		t := &snap.Teams[i]
		idx.byID[t.ID] = t
		idx.bySlug[t.Slug] = t
		if t.SharkfinHandle != "" {
			idx.byHandle[t.SharkfinHandle] = t
			idx.handles = append(idx.handles, t)
		}
	}
	// A project never takes the handle of a team or of an earlier project.
	for i := range snap.Teams {
		t := &snap.Teams[i]
		for j := range t.Projects {
			p := &t.Projects[j]
			idx.projectTeam[p.ID] = t
			if p.SharkfinHandle == "" || idx.byHandle[p.SharkfinHandle] != nil {
				continue
			}
			owner := p.HandleOwner(t)
			idx.byHandle[p.SharkfinHandle] = owner
			idx.handles = append(idx.handles, owner)
		}
	}
	return idx
}

// New loads the saved snapshot. It does not contact Hive; call Start for that.
func New(store domain.TeamDirectoryStore, cfg Config) (*Directory, error) {
	c, err := newClient(cfg)
	if err != nil {
		return nil, err
	}
	every := cfg.PollInterval
	if every <= 0 {
		every = PollInterval
	}
	d := &Directory{store: store, client: c, now: time.Now, every: every}
	snap, err := store.GetTeamSnapshot()
	if err != nil {
		log.Warn("teams: cannot load the saved team list; waiting for Hive", "err", err)
	} else if snap != nil {
		d.current.Store(newIndex(*snap))
	}
	return d, nil
}

// Start polls Hive in the background until Close, calling afterPoll (which may
// be nil) after every attempt, successful or not.
func (d *Directory) Start(afterPoll func()) {
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.done = make(chan struct{})
	go func() {
		defer close(d.done)
		ticker := time.NewTicker(d.every)
		defer ticker.Stop()
		for {
			err := d.Poll(ctx)
			if ctx.Err() == nil {
				d.recordPoll(err)
			}
			if err != nil && ctx.Err() == nil {
				log.Warn("teams: cannot refresh the team list from Hive", "err", err, "using_saved", d.Usable() == nil)
			}
			if ctx.Err() == nil && afterPoll != nil {
				afterPoll()
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Close stops polling and waits for an attempt in flight.
func (d *Directory) Close() {
	if d == nil || d.cancel == nil {
		return
	}
	d.once.Do(d.cancel)
	<-d.done
}

// Poll asks Hive for the directory once. On failure the current snapshot is
// left untouched.
func (d *Directory) Poll(ctx context.Context) error {
	if d == nil {
		return ErrDisabled
	}
	d.fetchMu.Lock()
	defer d.fetchMu.Unlock()
	cur := d.current.Load()
	etag := ""
	if cur != nil {
		etag = cur.snap.ETag
	}
	snap, err := d.client.fetch(ctx, etag)
	if err != nil {
		return err
	}
	if snap == nil { // not modified
		same := cur.snap
		snap = &same
	}
	return d.use(snap)
}

// use puts a snapshot that Hive just confirmed in use. The caller holds fetchMu.
func (d *Directory) use(snap *domain.TeamSnapshot) error {
	snap.CheckedAt = d.now().UTC()
	d.current.Store(newIndex(*snap))
	if err := d.store.SaveTeamSnapshot(*snap); err != nil {
		return fmt.Errorf("the team list is up to date but could not be saved: %w", err)
	}
	return nil
}

// ReadHistory asks Hive for the whole directory once, without an ETag, puts it in
// use as Poll does, and returns its creation history.
func (d *Directory) ReadHistory(ctx context.Context) (*History, error) {
	if d == nil {
		return nil, ErrDisabled
	}
	d.fetchMu.Lock()
	defer d.fetchMu.Unlock()
	snap, history, err := d.client.fetchHistory(ctx)
	if err != nil {
		return nil, err
	}
	return history, d.use(snap)
}

// ReadCheckpoint asks Hive for the creation history at one sequence number.
func (d *Directory) ReadCheckpoint(ctx context.Context, seq uint64) (*Checkpoint, error) {
	if d == nil {
		return nil, ErrDisabled
	}
	d.fetchMu.Lock()
	defer d.fetchMu.Unlock()
	return d.client.fetchCheckpoint(ctx, seq)
}

// Health describes the Hive sync for readiness checks.
type Health struct {
	// LastPollAt is when the latest poll finished (zero before the first).
	LastPollAt time.Time
	// LastPollErr is the error of the latest poll, nil when it succeeded.
	LastPollErr error
	// Usable is nil when team membership can be relied on (see Usable).
	Usable error
}

func (d *Directory) recordPoll(err error) {
	d.pollMu.Lock()
	d.lastPollAt = d.now()
	d.lastPollErr = err
	d.pollMu.Unlock()
}

// Health reports the outcome of the latest background poll and whether the
// current snapshot is usable.
func (d *Directory) Health() Health {
	if d == nil {
		return Health{Usable: ErrDisabled}
	}
	d.pollMu.Lock()
	h := Health{LastPollAt: d.lastPollAt, LastPollErr: d.lastPollErr}
	d.pollMu.Unlock()
	h.Usable = d.Usable()
	return h
}

// Usable returns nil when team membership can be relied on, or the reason why
// not.
func (d *Directory) Usable() error {
	if d == nil {
		return ErrDisabled
	}
	_, err := d.fresh()
	return err
}

// Membership identifies who is in which team now: it stays the same until that
// changes, or until the list can't be relied on any more.
func (d *Directory) Membership() string {
	if d == nil {
		return ""
	}
	cur, err := d.fresh()
	if err != nil {
		return ""
	}
	raw, err := json.Marshal(cur.snap.Teams)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (d *Directory) fresh() (*index, error) {
	cur := d.current.Load()
	if cur == nil {
		return nil, ErrNoSnapshot
	}
	if d.now().Sub(cur.snap.CheckedAt) >= MaxAge {
		return nil, ErrExpired
	}
	return cur, nil
}

// InTeam reports whether the caller is in the team. It is false for unknown
// teams and whenever the snapshot is not usable.
func (d *Directory) InTeam(slug, subject, username string) bool {
	if d == nil {
		return false
	}
	cur, err := d.fresh()
	if err != nil {
		return false
	}
	t := cur.bySlug[slug]
	return t != nil && t.HasMember(subject, username)
}

// InTeamID is InTeam by the team's ID.
func (d *Directory) InTeamID(id, subject, username string) bool {
	if d == nil {
		return false
	}
	cur, err := d.fresh()
	if err != nil {
		return false
	}
	t := cur.byID[id]
	return t != nil && t.HasMember(subject, username)
}

// ShareTeam reports whether two callers are in the same team. It is false
// whenever the snapshot is not usable.
func (d *Directory) ShareTeam(subjectA, usernameA, subjectB, usernameB string) bool {
	if d == nil {
		return false
	}
	cur, err := d.fresh()
	if err != nil {
		return false
	}
	for i := range cur.snap.Teams {
		t := &cur.snap.Teams[i]
		if t.HasMember(subjectA, usernameA) && t.HasMember(subjectB, usernameB) {
			return true
		}
	}
	return false
}

// Exists reports whether a usable snapshot contains the team.
func (d *Directory) Exists(slug string) bool {
	if d == nil {
		return false
	}
	cur, err := d.fresh()
	return err == nil && cur.bySlug[slug] != nil
}

// TeamBySlug returns the team, nil when Hive does not have it, or an error when
// the snapshot is not usable.
func (d *Directory) TeamBySlug(slug string) (*domain.Team, error) {
	if d == nil {
		return nil, ErrDisabled
	}
	cur, err := d.fresh()
	if err != nil {
		return nil, err
	}
	return cur.bySlug[slug], nil
}

// CurrentTeam returns the team with the given ID, nil when Hive does not have
// it, or an error when the snapshot is not usable. Unlike TeamByID it may decide
// access.
func (d *Directory) CurrentTeam(id string) (*domain.Team, error) {
	if d == nil {
		return nil, ErrDisabled
	}
	cur, err := d.fresh()
	if err != nil {
		return nil, err
	}
	return cur.byID[id], nil
}

// ProjectTeam returns the team that owns the project, nil when Hive does not
// have the project, or an error when the snapshot is not usable.
func (d *Directory) ProjectTeam(projectID string) (*domain.Team, error) {
	if d == nil {
		return nil, ErrDisabled
	}
	cur, err := d.fresh()
	if err != nil {
		return nil, err
	}
	return cur.projectTeam[projectID], nil
}

// TeamByID returns the team, or nil. It also consults an expired snapshot, so
// use it only to show a team, never to decide access.
func (d *Directory) TeamByID(id string) *domain.Team {
	if d == nil || id == "" {
		return nil
	}
	cur := d.current.Load()
	if cur == nil {
		return nil
	}
	return cur.byID[id]
}

// TeamsOf returns the teams the caller is in. Like TeamByID it also consults an
// expired snapshot and must not decide access.
func (d *Directory) TeamsOf(subject, username string) []*domain.Team {
	if d == nil {
		return nil
	}
	cur := d.current.Load()
	if cur == nil {
		return nil
	}
	var out []*domain.Team
	for i := range cur.snap.Teams {
		if t := &cur.snap.Teams[i]; t.HasMember(subject, username) {
			out = append(out, t)
		}
	}
	return out
}

// HandleTeam returns the team that owns the handle, or nil. For the handle of a
// project that is its domain.Project.HandleOwner. Unlike the other
// lookups it also consults an expired snapshot, so an outage does not turn a
// team handle back into an ordinary one; check Usable before trusting members.
func (d *Directory) HandleTeam(handle string) *domain.Team {
	if d == nil {
		return nil
	}
	cur := d.current.Load()
	if cur == nil {
		return nil
	}
	return cur.byHandle[handle]
}

// HandleVisibleTo reports whether the caller is in the team that has the handle,
// itself or through one of its projects.
func (d *Directory) HandleVisibleTo(handle, subject, username string) bool {
	if d == nil {
		return false
	}
	cur, err := d.fresh()
	if err != nil {
		return false
	}
	t := cur.byHandle[handle]
	if t == nil {
		return false
	}
	owner := cur.projectTeam[t.ID]
	return t.HasMember(subject, username) || (owner != nil && owner.HasMember(subject, username))
}

// HandleTeams returns every owner of a handle (see HandleTeam), or nil when the snapshot is
// not usable.
func (d *Directory) HandleTeams() []*domain.Team {
	if d == nil {
		return nil
	}
	cur, err := d.fresh()
	if err != nil {
		return nil
	}
	return cur.handles
}

// ReservesName reports whether an agent, a handle or the mention group of a team
// has the name, ignoring case. It also consults an expired snapshot. The error
// says why false can't be relied on; a disabled Directory reserves nothing.
func (d *Directory) ReservesName(name string) (bool, error) {
	if d == nil {
		return false, nil
	}
	cur, err := d.fresh()
	if err != nil {
		cur = d.current.Load()
	}
	if cur == nil {
		return false, err
	}
	return cur.reservesName(name), err
}

func (cur *index) reservesName(name string) bool {
	if name == "" {
		return false
	}
	for handle := range cur.byHandle {
		if strings.EqualFold(handle, name) {
			return true
		}
	}
	return slices.ContainsFunc(cur.snap.Teams, func(t domain.Team) bool {
		return strings.EqualFold(domain.TeamGroupSlug(t.Slug), name) || slices.ContainsFunc(t.Members, func(m domain.TeamMember) bool {
			return m.Kind == domain.TeamMemberAgent && (strings.EqualFold(m.Username, name) || strings.EqualFold(m.AgentID(), name))
		})
	})
}

// Teams returns every team in the snapshot, and false when the snapshot is not
// usable.
func (d *Directory) Teams() ([]domain.Team, bool) {
	if d == nil {
		return nil, false
	}
	cur, err := d.fresh()
	if err != nil {
		return nil, false
	}
	return cur.snap.Teams, true
}
