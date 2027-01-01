// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/log"
	"github.com/fsnotify/fsnotify"
)

const defaultDebounce = 100 * time.Millisecond

// Reloader loads a HuJSON policy file and atomically hot-reloads it on file
// changes (via fsnotify watching the parent directory so atomic renames work)
// or explicit Reload() calls without restarting the server.
type Reloader struct {
	path     string
	baseName string
	current  atomic.Pointer[Policy]
	mu       sync.Mutex
	lastHash [32]byte
	raw      []byte
	teams    TeamMatcher
	outside  []OutsidePrefixes
	watcher  *fsnotify.Watcher
	debounce time.Duration
	stopCh   chan struct{}
	doneCh   chan struct{}
	closed   atomic.Bool
	required atomic.Bool
	unified  atomic.Bool

	hooksMu sync.Mutex
	hooks   []func()
}

// ErrNoRules refuses a document that would leave everyone without permissions.
var ErrNoRules = errors.New("the policy's rules are active, so it needs a \"sharkfin\" section with rules")

// SetUnified switches between the database roles (off) and the policy's rules
// (on) as what decides about role permissions.
func (r *Reloader) SetUnified(on bool) {
	r.mu.Lock()
	r.unified.Store(on)
	r.storeLocked(r.current.Load())
	r.mu.Unlock()
	r.changed()
}

// OnChange registers a function to call after every change of the active policy.
// It must not block.
func (r *Reloader) OnChange(f func()) {
	r.hooksMu.Lock()
	defer r.hooksMu.Unlock()
	r.hooks = append(r.hooks, f)
}

func (r *Reloader) changed() {
	r.hooksMu.Lock()
	hooks := slices.Clone(r.hooks)
	r.hooksMu.Unlock()
	for _, f := range hooks {
		f()
	}
}

// Unified reports whether an admin activated the policy's rules.
func (r *Reloader) Unified() bool { return r != nil && r.unified.Load() }

// NewDynamicReloader creates an in-memory Reloader (without an fsnotify file
// watcher) whose active policy can be atomically swapped via SetPolicy. outside
// lists the prefixes of the additional OIDC issuers, if any.
func NewDynamicReloader(initial *Policy, raw []byte, outside ...OutsidePrefixes) *Reloader {
	r := &Reloader{outside: outside}
	if initial != nil || len(raw) > 0 {
		r.SetPolicy(initial, raw)
	}
	return r
}

// NewReloader loads filePath immediately (failing if missing or invalid) and
// starts an fsnotify watcher on its parent directory. outside is as for
// NewDynamicReloader.
func NewReloader(ctx context.Context, filePath string, debounce time.Duration, outside ...OutsidePrefixes) (*Reloader, error) {
	if debounce <= 0 {
		debounce = defaultDebounce
	}
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return nil, fmt.Errorf("resolve policy path %s: %w", filePath, err)
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create fsnotify watcher: %w", err)
	}
	if err := w.Add(filepath.Dir(absPath)); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("watch policy dir %s: %w", filepath.Dir(absPath), err)
	}

	r := &Reloader{
		path:     absPath,
		baseName: filepath.Base(absPath),
		watcher:  w,
		debounce: debounce,
		outside:  outside,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	if err := r.Reload(); err != nil {
		_ = w.Close()
		return nil, err
	}

	go r.watchLoop(ctx)
	return r, nil
}

// Current returns the active validated policy. Without one it returns nil, or
// a policy that grants nothing after Require.
func (r *Reloader) Current() *Policy {
	if r == nil {
		return nil
	}
	if pol := r.current.Load(); pol != nil {
		return pol
	}
	if r.required.Load() {
		return denyAll
	}
	return nil
}

var denyAll = DenyAll()

// Require makes a missing policy deny everyone instead of leaving access open.
func (r *Reloader) Require() { r.required.Store(true) }

// SetPolicy atomically replaces the active policy and stores a copy of its
// raw HuJSON bytes.
func (r *Reloader) SetPolicy(pol *Policy, raw []byte) {
	if r == nil {
		return
	}
	copied := make([]byte, len(raw))
	copy(copied, raw)
	sum := sha256.Sum256(copied)

	defer r.changed() // after unlocking
	r.mu.Lock()
	defer r.mu.Unlock()
	r.storeLocked(pol)
	r.raw = copied
	r.lastHash = sum
}

// SetTeams makes the active and all later policies resolve "team:<slug>"
// principals with m.
func (r *Reloader) SetTeams(m TeamMatcher) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.teams = m
	r.storeLocked(r.current.Load())
}

// teamIDMatcher is what a TeamMatcher can do for channels that belong to a team.
type teamIDMatcher interface {
	InTeamID(id, subject, username string) bool
}

func inTeamID(m TeamMatcher, id string, who Person) bool {
	ids, ok := m.(teamIDMatcher)
	return ok && id != "" && ids.InTeamID(id, who.Subject, who.GrantName())
}

// nameReserver is what a TeamMatcher can do to keep names from outsiders.
type nameReserver interface {
	ReservesName(name string) (bool, error)
}

// ReservesName reports whether an agent, a handle or a team group in Hive has
// the name, also when it has never been used in Sharkfin. An error means that
// Hive is configured but its names aren't known now; true still counts then.
func (r *Reloader) ReservesName(name string) (bool, error) {
	if r == nil {
		return false, nil
	}
	r.mu.Lock()
	m, ok := r.teams.(nameReserver)
	r.mu.Unlock()
	if !ok {
		return false, nil
	}
	return m.ReservesName(name)
}

// InTeamID reports whether who is in the Hive team with the given ID now. It
// needs no active policy, and is false when that can't be told.
func (r *Reloader) InTeamID(id string, who Person) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	m := r.teams
	r.mu.Unlock()
	return inTeamID(m, id, who)
}

// everyTeam says that everybody is in every team.
type everyTeam struct{}

func (everyTeam) InTeam(_, _, _ string) bool       { return true }
func (everyTeam) InTeamID(_, _, _ string) bool     { return true }
func (everyTeam) ShareTeam(_, _, _, _ string) bool { return true }

// AssumingTeams returns a copy of r with the policy of now, under which everybody
// is in every team. It shows what somebody could do while the teams aren't known:
// never use it to allow anything.
func (r *Reloader) AssumingTeams() *Reloader {
	out := &Reloader{teams: everyTeam{}}
	out.unified.Store(r.Unified())
	if pol := r.Current(); pol != nil {
		out.current.Store(pol.WithTeams(everyTeam{}))
	}
	return out
}

// CheckOutsiders is Policy.CheckOutsiders with the configured issuers.
func (r *Reloader) CheckOutsiders(pol *Policy) error {
	if r == nil {
		return pol.CheckOutsiders()
	}
	return pol.CheckOutsiders(r.outside...)
}

// RunTests is the function RunTests with the configured issuers.
func (r *Reloader) RunTests(pol *Policy, testData []byte) ([]TestResult, error) {
	if r == nil {
		return RunTests(pol, testData)
	}
	return RunTests(pol, testData, r.outside...)
}

// storeLocked publishes pol bound to the configured team matcher. Entries that
// may no longer be saved (see CheckOutsiders) don't stop an older policy from
// loading, but grant nothing. Its rules make administrators only once they are
// active.
func (r *Reloader) storeLocked(pol *Policy) {
	pol, ignored := pol.withoutOutsiders(r.outside)
	for _, entry := range ignored {
		log.Warn("policy: ignoring a group, group member or channel rule entry that names outside users directly; use team:<slug>", "entry", entry)
	}
	if r.teams != nil {
		pol = pol.WithTeams(r.teams)
	}
	r.current.Store(pol.withPending(!r.Unified()))
}

// Path returns the watched file path for file-backed reloaders, or "" in DB mode.
func (r *Reloader) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Source returns "file", "db", or "none" depending on reloader configuration and state.
func (r *Reloader) Source() string {
	if r == nil {
		return "none"
	}
	if r.path != "" {
		return "file"
	}
	if r.current.Load() != nil {
		return "db"
	}
	return "none"
}

// Raw returns a copy of the active raw policy document bytes.
func (r *Reloader) Raw() []byte {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.raw) == 0 {
		return nil
	}
	out := make([]byte, len(r.raw))
	copy(out, r.raw)
	return out
}

// Reload reads and parses the policy file, swapping it in atomically if valid
// and changed. On read or parse failure, the previous policy remains active.
func (r *Reloader) Reload() error {
	if r == nil || r.path == "" {
		return nil
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		return fmt.Errorf("read policy %s: %w", r.path, err)
	}
	sum := sha256.Sum256(data)

	swapped := false
	defer func() { // after unlocking
		if swapped {
			r.changed()
		}
	}()
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.current.Load() != nil && sum == r.lastHash {
		return nil
	}
	pol, err := Parse(data)
	if err != nil {
		return fmt.Errorf("parse policy %s: %w", r.path, err)
	}
	if r.Unified() && len(pol.Rules) == 0 {
		return fmt.Errorf("policy %s: %w", r.path, ErrNoRules)
	}
	copied := make([]byte, len(data))
	copy(copied, data)
	swapped = true
	r.storeLocked(pol)
	r.raw = copied
	r.lastHash = sum
	return nil
}

func (r *Reloader) watchLoop(ctx context.Context) {
	defer close(r.doneCh)
	defer func() { _ = r.watcher.Close() }()

	var timer *time.Timer
	var timerC <-chan time.Time

	trigger := func() {
		if timer == nil {
			timer = time.NewTimer(r.debounce)
			timerC = timer.C
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(r.debounce)
		}
	}

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-r.stopCh:
			if timer != nil {
				timer.Stop()
			}
			return
		case ev, ok := <-r.watcher.Events:
			if !ok {
				return
			}
			if filepath.Base(ev.Name) != r.baseName {
				continue
			}
			if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) || ev.Has(fsnotify.Rename) {
				trigger()
			}
		case err, ok := <-r.watcher.Errors:
			if !ok {
				return
			}
			log.Warn("policy watcher error", "path", r.path, "err", err)
		case <-timerC:
			timerC = nil
			timer = nil
			prev := r.lastHash
			if err := r.Reload(); err != nil {
				log.Warn("policy reload failed; keeping previous policy", "path", r.path, "err", err)
			} else if r.lastHash != prev {
				log.Info("policy reloaded", "path", r.path)
			}
		}
	}
}

// Close stops the fsnotify watcher goroutine.
func (r *Reloader) Close() {
	if r == nil || r.watcher == nil {
		return
	}
	if r.closed.CompareAndSwap(false, true) {
		close(r.stopCh)
		<-r.doneCh
	}
}
