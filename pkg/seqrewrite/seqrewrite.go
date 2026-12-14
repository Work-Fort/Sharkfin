// SPDX-License-Identifier: Apache-2.0

// Package seqrewrite rewrites pre-cutover message references that used
// global message ids (#channel#<id>, #channel/<id>, ?channel=<ch>&message_id=<id>)
// into per-channel seq references, using a frozen cutover map. A reference
// is rewritten only when (channel, id) is present in the map, so unknown
// references, and references created after the cutover, are left untouched.
package seqrewrite

import (
	"errors"
	"regexp"
	"strconv"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Map is the frozen cutover map: channel name -> old global id -> seq.
// The JSON shape is {"cutoff_max_id": N, "channels": {"<ch>": {"<old_id>": <seq>}}}.
type Map struct {
	CutoffMaxID int64                       `json:"cutoff_max_id"`
	Channels    map[string]map[string]int64 `json:"channels"`
}

// FromEntries builds a Map from store seq-map entries.
func FromEntries(cutoffMaxID int64, entries []domain.SeqMapEntry) *Map {
	m := &Map{CutoffMaxID: cutoffMaxID, Channels: map[string]map[string]int64{}}
	for _, e := range entries {
		ch := m.Channels[e.Channel]
		if ch == nil {
			ch = map[string]int64{}
			m.Channels[e.Channel] = ch
		}
		ch[strconv.FormatInt(e.ID, 10)] = e.Seq
	}
	return m
}

// Lookup returns the seq for (channel, old id).
func (m *Map) Lookup(channel, id string) (int64, bool) {
	if m == nil {
		return 0, false
	}
	ch, ok := m.Channels[channel]
	if !ok {
		return 0, false
	}
	seq, ok := ch[id]
	return seq, ok
}

// Channel names are [A-Za-z0-9_-]{1,64} (domain.ValidateChannelName).
const chanPat = `[A-Za-z0-9_-]{1,64}`

var (
	// #channel#123 or #channel/123, not preceded by a name character or
	// another '#'/'/'(so path fragments and ##x are not matched), and not
	// followed by more digits or name characters.
	hashRefRe = regexp.MustCompile(`(^|[^A-Za-z0-9_#/&-])#(` + chanPat + `)([#/])([0-9]+)\b`)
	// ?channel=<ch>&message_id=<id> (also &channel=...).
	queryRefRe = regexp.MustCompile(`([?&])channel=(` + chanPat + `)&message_id=([0-9]+)\b`)
)

// Rewrite returns text with every mapped reference rewritten to its seq and
// the number of references changed (a #channel#N whose id already equals its
// seq is left as-is and not counted).
func (m *Map) Rewrite(text string) (string, int) {
	n := 0
	text = hashRefRe.ReplaceAllStringFunc(text, func(match string) string {
		sm := hashRefRe.FindStringSubmatch(match)
		seq, ok := m.Lookup(sm[2], sm[4])
		if !ok || strconv.FormatInt(seq, 10) == sm[4] {
			return match
		}
		n++
		return sm[1] + "#" + sm[2] + sm[3] + strconv.FormatInt(seq, 10)
	})
	text = queryRefRe.ReplaceAllStringFunc(text, func(match string) string {
		sm := queryRefRe.FindStringSubmatch(match)
		seq, ok := m.Lookup(sm[2], sm[3])
		if !ok {
			return match
		}
		n++
		return sm[1] + "channel=" + sm[2] + "&seq=" + strconv.FormatInt(seq, 10)
	})
	return text, n
}

// GuardSetting records the cutoff of the last applied store rewrite; a
// second run is refused unless forced.
const GuardSetting = "seq_refs_rewritten_max_id"

// MaxSamples caps the sample diffs reported by RewriteStore.
const MaxSamples = 20

// ErrAlreadyRewritten is returned when an apply run finds GuardSetting set
// and force is false.
var ErrAlreadyRewritten = errors.New("message references were already rewritten; pass force to re-run")

// ErrCutoffBeyondLatest is returned when the cutoff exceeds the latest
// message id.
var ErrCutoffBeyondLatest = errors.New("cutoff_max_id is beyond the latest message id")

// Store is the subset of domain.Store used by RewriteStore.
type Store interface {
	ExportSeqMap(maxID *int64) ([]domain.SeqMapEntry, error)
	ListMessagesUpToID(maxID int64) ([]domain.MessageBody, error)
	UpdateMessageBodies(bodies map[int64]string) error
	GetSetting(key string) (string, error)
	SetSetting(key, value string) error
}

// Sample is one rewritten message body.
type Sample struct {
	ID     int64  `json:"id"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Result reports a RewriteStore run.
type Result struct {
	CutoffMaxID     int64    `json:"cutoff_max_id"`
	DryRun          bool     `json:"dry_run"`
	Applied         bool     `json:"applied"`
	Scanned         int      `json:"scanned"`
	ChangedMessages int      `json:"changed_messages"`
	Replacements    int      `json:"replacements"`
	Samples         []Sample `json:"samples"`
	// PreviousCutoff is GuardSetting's value before this run, if any.
	PreviousCutoff string `json:"previous_cutoff,omitempty"`
}

// BuildMap returns the cutoff map for messages with id <= cutoff. A cutoff
// of 0 means "every message"; the returned map's CutoffMaxID is then the
// latest message id.
func BuildMap(s Store, cutoff int64) (*Map, error) {
	var maxID *int64
	if cutoff > 0 {
		maxID = &cutoff
	}
	entries, err := s.ExportSeqMap(maxID)
	if err != nil {
		return nil, err
	}
	if cutoff == 0 && len(entries) > 0 {
		cutoff = entries[len(entries)-1].ID
	}
	return FromEntries(cutoff, entries), nil
}

// RewriteStore rewrites references in message bodies with id <= cutoff
// using the map of those same messages. With dryRun it only reports. An
// applied run records GuardSetting and refuses to run again unless force.
func RewriteStore(s Store, cutoff int64, dryRun, force bool) (*Result, error) {
	if cutoff <= 0 {
		return nil, errors.New("cutoff_max_id must be positive")
	}
	res := &Result{CutoffMaxID: cutoff, DryRun: dryRun, Samples: []Sample{}}
	if prev, err := s.GetSetting(GuardSetting); err == nil && prev != "" {
		res.PreviousCutoff = prev
		if !dryRun && !force {
			return res, ErrAlreadyRewritten
		}
	}
	latest, err := BuildMap(s, 0)
	if err != nil {
		return nil, err
	}
	if cutoff > latest.CutoffMaxID {
		return res, ErrCutoffBeyondLatest
	}
	m, err := BuildMap(s, cutoff)
	if err != nil {
		return nil, err
	}
	bodies, err := s.ListMessagesUpToID(cutoff)
	if err != nil {
		return nil, err
	}
	res.Scanned = len(bodies)
	updates := map[int64]string{}
	for _, b := range bodies {
		out, n := m.Rewrite(b.Body)
		if n == 0 {
			continue
		}
		updates[b.ID] = out
		res.ChangedMessages++
		res.Replacements += n
		if len(res.Samples) < MaxSamples {
			res.Samples = append(res.Samples, Sample{ID: b.ID, Before: b.Body, After: out})
		}
	}
	if dryRun {
		return res, nil
	}
	if err := s.UpdateMessageBodies(updates); err != nil {
		return nil, err
	}
	if err := s.SetSetting(GuardSetting, strconv.FormatInt(cutoff, 10)); err != nil {
		return nil, err
	}
	res.Applied = true
	return res, nil
}
