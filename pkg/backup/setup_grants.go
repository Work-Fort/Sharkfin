// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// exportSetupGrants returns nil when nothing was ever saved.
func exportSetupGrants(s domain.Store) (*BackupSetupGrants, error) {
	rules, revision, err := s.ListSetupGrantRules()
	if err != nil {
		return nil, err
	}
	grants, err := s.ListSetupGrants(domain.SetupGrantFilter{IncludeRevoked: true})
	if err != nil {
		return nil, err
	}
	if revision == 0 && len(rules)+len(grants) == 0 {
		return nil, nil
	}
	out := &BackupSetupGrants{Revision: revision}
	for _, r := range rules {
		out.Rules = append(out.Rules, BackupSetupRule{
			ServicePrincipal: r.ServicePrincipal, Operation: r.Operation, State: r.State,
			DirectoryEpoch: r.Cutoff.DirectoryEpoch, OptInAfterSeq: r.Cutoff.OptInAfterSeq, CutoffDigest: r.Cutoff.CutoffDigest,
			SuspensionReason: r.SuspensionReason, Revision: r.Revision, UpdatedBy: r.UpdatedBy.Username, UpdatedByKind: r.UpdatedBy.Kind, UpdatedAt: r.UpdatedAt,
		})
	}
	for _, g := range grants {
		out.Grants = append(out.Grants, BackupSetupGrant{
			ServicePrincipal: g.ServicePrincipal, Operation: g.Operation, TeamID: g.TeamID, State: g.State, RuleRevision: g.RuleRevision,
			IssuedAt: g.IssuedAt, RevokedAt: g.RevokedAt, RevokedBy: g.RevokedBy.Username, RevokedByKind: g.RevokedBy.Kind,
		})
	}
	return out, nil
}

func importSetupGrants(s BackupStore, b *BackupSetupGrants, identityIDs map[string]string) error {
	if b == nil {
		return nil
	}
	// The identities have new IDs. One that is gone keeps its name.
	actor := func(name, kind string) domain.SetupGrantActor {
		return domain.SetupGrantActor{ID: identityIDs[name], Username: name, Kind: kind}
	}
	rules := make([]domain.SetupGrantRule, 0, len(b.Rules))
	for _, r := range b.Rules {
		rules = append(rules, domain.SetupGrantRule{
			ServicePrincipal: r.ServicePrincipal, Operation: r.Operation, State: r.State,
			Cutoff:           domain.SetupGrantCutoff{DirectoryEpoch: r.DirectoryEpoch, OptInAfterSeq: r.OptInAfterSeq, CutoffDigest: r.CutoffDigest},
			SuspensionReason: r.SuspensionReason, Revision: r.Revision, UpdatedBy: actor(r.UpdatedBy, r.UpdatedByKind), UpdatedAt: r.UpdatedAt,
		})
	}
	grants := make([]domain.SetupGrant, 0, len(b.Grants))
	for _, g := range b.Grants {
		grants = append(grants, domain.SetupGrant{
			SetupGrantKey: domain.SetupGrantKey{ServicePrincipal: g.ServicePrincipal, Operation: g.Operation, TeamID: g.TeamID},
			State:         g.State, RuleRevision: g.RuleRevision, IssuedAt: g.IssuedAt, RevokedAt: g.RevokedAt, RevokedBy: actor(g.RevokedBy, g.RevokedByKind),
		})
	}
	if err := s.ImportSetupGrants(rules, grants, b.Revision); err != nil {
		return fmt.Errorf("restore setup grants: %w", err)
	}
	return nil
}
