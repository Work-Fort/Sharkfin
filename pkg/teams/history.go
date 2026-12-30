// SPDX-License-Identifier: Apache-2.0
package teams

import (
	"fmt"
	"math"

	hivev1 "github.com/Work-Fort/Proto/gen/go/workfort/hive/v1"
	"github.com/Work-Fort/Proto/wire"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// The creation history of Hive's teams proves which teams were created after an
// administrator opted in to setup grants. The checks here are those of "Issuing
// a grant" in workfort/common/v1/delegation_opt_in.proto.

// Tip is the end of Hive's team history in one answer.
type Tip struct {
	Epoch     string
	Watermark uint64
	Digest    string
}

// History is the creation history in one read of the directory.
type History struct {
	Tip
	// Complete: Hive sent all three fields of the tip. An older Hive, or one that
	// still fills them in, doesn't.
	Complete bool
	teams    []historyTeam
}

type historyTeam struct {
	id     string
	seq    uint64
	digest string
}

// Checkpoint is the history at one sequence number, with the tip of that moment.
type Checkpoint struct {
	Tip
	Seq           uint64
	HistoryDigest string
}

func decodeHistory(body []byte) (*History, error) {
	var dir hivev1.TeamDirectory
	if err := wire.Unmarshal(body, &dir); err != nil {
		return nil, fmt.Errorf("invalid Hive response: %w", err)
	}
	h := &History{
		Tip: Tip{Epoch: dir.GetDirectoryEpoch(), Watermark: dir.GetTeamCreationWatermark(), Digest: dir.GetTeamCreationDigest()},
		// The database stores signed numbers. Hive never gets that far.
		Complete: dir.GetDirectoryEpoch() != "" && dir.TeamCreationWatermark != nil && dir.GetTeamCreationWatermark() <= math.MaxInt64 && dir.GetTeamCreationDigest() != "",
	}
	for _, t := range dir.Teams {
		h.teams = append(h.teams, historyTeam{id: t.GetId(), seq: t.GetCreatedSeq(), digest: t.GetCreationHistoryDigest()})
	}
	return h, nil
}

func decodeCheckpoint(body []byte) (*Checkpoint, error) {
	var p hivev1.TeamCreationCheckpoint
	if err := wire.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("invalid Hive response: %w", err)
	}
	return &Checkpoint{
		Tip: Tip{Epoch: p.GetDirectoryEpoch(), Watermark: p.GetTeamCreationWatermark(), Digest: p.GetTeamCreationDigest()},
		Seq: p.GetSeq(), HistoryDigest: p.GetHistoryDigest(),
	}, nil
}

// HasTeam reports whether this read of the directory has the team.
func (h *History) HasTeam(id string) bool { return h.team(id) != nil }

func (h *History) team(id string) *historyTeam {
	for i := range h.teams {
		if h.teams[i].id == id {
			return &h.teams[i]
		}
	}
	return nil
}

// contradictory reports whether the numbers and digests can't all be true.
func (h *History) contradictory() bool {
	seen := map[uint64]bool{}
	for _, t := range h.teams {
		if t.seq == 0 {
			continue
		}
		if seen[t.seq] || t.seq > h.Watermark || (t.seq == h.Watermark && t.digest != "" && t.digest != h.Digest) {
			return true
		}
		seen[t.seq] = true
	}
	return false
}

// rewritten says how a later tip shows that the history was changed since an
// earlier one, "" when it wasn't. New teams are no change.
func rewritten(before, after Tip) string {
	switch {
	case after.Epoch != before.Epoch:
		return domain.SuspendedEpochChanged
	case after.Watermark < before.Watermark:
		return domain.SuspendedHistoryRegressed
	case after.Watermark == before.Watermark && after.Digest != before.Digest:
		return domain.SuspendedHistoryMismatch
	}
	return ""
}

// Outcome is what a proof says about issuing a grant.
type Outcome int

const (
	// NotProven: the team can't be shown to be new. The zero value, so that
	// nothing is issued by accident.
	NotProven Outcome = iota
	// Proven: the team was created after the cutoff.
	Proven
	// Unreadable: the checkpoint can't be read now.
	Unreadable
	// ReadAgain: teams were created between the two reads.
	ReadAgain
	// Changed: Hive's history is no longer the one of the cutoff.
	Changed
)

// Proof checks one call against the cutoff of a rule. It remembers every tip the
// call has read, so that a history that goes back in between is noticed.
type Proof struct {
	Cutoff domain.SetupGrantCutoff
	TeamID string
	// Checkpoint reads the history at a sequence number.
	Checkpoint func(seq uint64) (*Checkpoint, error)

	seen []Tip
}

// Check checks one read of the directory. The string says why, for Changed.
func (p *Proof) Check(h *History) (Outcome, string) {
	if !h.Complete {
		return NotProven, ""
	}
	for _, before := range p.seen {
		if why := rewritten(before, h.Tip); why != "" {
			return Changed, why
		}
	}
	seq := uint64(p.Cutoff.OptInAfterSeq)
	switch {
	case h.contradictory():
		return NotProven, ""
	case h.Epoch != p.Cutoff.DirectoryEpoch:
		return Changed, domain.SuspendedEpochChanged
	case h.Watermark < seq:
		return Changed, domain.SuspendedHistoryRegressed
	}
	digest, outcome, why := p.digestAt(h, seq)
	switch {
	case outcome != Proven:
		return outcome, why
	case digest == "":
		return NotProven, ""
	case digest != p.Cutoff.CutoffDigest:
		return Changed, domain.SuspendedHistoryMismatch
	}
	if t := h.team(p.TeamID); t == nil || t.seq == 0 || t.digest == "" || t.seq <= seq {
		return NotProven, ""
	}
	return Proven, ""
}

// digestAt returns Hive's history digest at the cutoff, with Proven.
func (p *Proof) digestAt(h *History, seq uint64) (string, Outcome, string) {
	if h.Watermark == seq {
		return h.Digest, Proven, ""
	}
	for _, t := range h.teams {
		if seq > 0 && t.seq == seq {
			return t.digest, Proven, ""
		}
	}
	// The team at the cutoff was deleted, or there was none.
	point, err := p.Checkpoint(seq)
	if err != nil {
		return "", Unreadable, ""
	}
	if point.Epoch == "" || point.HistoryDigest == "" || point.Digest == "" || point.Seq != seq {
		return "", NotProven, ""
	}
	if why := rewritten(h.Tip, point.Tip); why != "" {
		return "", Changed, why
	}
	if point.HistoryDigest == p.Cutoff.CutoffDigest && point.Watermark > h.Watermark {
		p.seen = append(p.seen, h.Tip, point.Tip)
		return "", ReadAgain, ""
	}
	return point.HistoryDigest, Proven, ""
}
