// The setup grant rules and grants of a server, by workfort/common/v1/delegation_opt_in.proto, for the unit
// and the browser tests: issuing real grants takes a Hive with a team history and an OIDC sign-in.
export const OPS = ['preview', 'create', 'archive'].map((o) => `sharkfin:provisioning:channel_${o}`);
export const [PREVIEW, CREATE, ARCHIVE] = OPS as [string, string, string];
const AT = '2026-12-30T12:00:00Z';

export interface WireGrant {
  service_principal: string;
  operation: string;
  team_id: string;
  state: string;
  rule_revision: string;
  issued_at: string;
  revoked_at?: string;
}
export interface Reply {
  status: number;
  body: unknown;
}

export class SetupGrantsServer {
  revision = 0;
  readonly rules = new Map<string, { service: string; operation: string; state: string; cutoff: number }>();
  grants: WireGrant[] = [];
  /** Every change that was asked for: the path and the body. */
  readonly changes: { path: string; body: any }[] = [];

  rule(service: string, operation: string, state: string, cutoff = 1200) {
    this.revision++;
    this.rules.set(`${service} ${operation}`, { service, operation, state, cutoff });
  }
  issue(service: string, operation: string, team: string) {
    this.grants.push({ service_principal: service, operation, team_id: team, state: 'SETUP_GRANT_STATE_ACTIVE', rule_revision: '1', issued_at: AT });
    const key = (g: WireGrant) => `${g.service_principal} ${g.operation} ${g.team_id}`;
    this.grants.sort((a, b) => (key(a) < key(b) ? -1 : 1));
  }
  active = () => this.grants.filter((g) => g.state === 'SETUP_GRANT_STATE_ACTIVE').map((g) => `${g.operation.split('_').pop()} ${g.team_id}`);

  private wireRules() {
    return [...this.rules.values()].map((r) => ({
      service_principal: r.service,
      operation: r.operation,
      state: `SETUP_GRANT_RULE_STATE_${r.state.toUpperCase()}`,
      cutoff: { directory_epoch: 'e', opt_in_after_seq: String(r.cutoff), cutoff_digest: 'd' },
      ...(r.state === 'suspended' ? { suspension_reason: 'SETUP_GRANT_SUSPENSION_REASON_HISTORY_MISMATCH' } : { updated_by: { id: '1', username: 'overseer', kind: 'user' } }),
      revision: String(this.revision),
      updated_at: AT,
      active_grant_count: this.grants.filter((g) => g.service_principal === r.service && g.operation === r.operation && g.state.endsWith('ACTIVE')).length,
    }));
  }
  private revoke(match: (g: WireGrant) => boolean): number {
    const hit = this.grants.filter((g) => g.state.endsWith('ACTIVE') && match(g));
    for (const g of hit) Object.assign(g, { state: 'SETUP_GRANT_STATE_REVOKED', revoked_at: AT });
    return hit.length;
  }

  answer(url: string, body?: any): Reply {
    const { pathname, searchParams: q } = new URL(url, 'http://x');
    const path = pathname.split('/api/v1/policy/setup-grants/')[1]!;
    if (body) this.changes.push({ path, body });
    const ok = (reply: unknown): Reply => ({ status: 200, body: reply });
    switch (path) {
      case 'rules':
        return ok({ rules: this.wireRules(), operations: OPS, revision: String(this.revision) });
      case 'rules/enable':
        if (body.base_revision !== String(this.revision)) {
          return { status: 409, body: { code: 'PROVISIONING_ERROR_CODE_POLICY_REVISION_STALE', message: 'The rules changed. Load them again.' } };
        }
      // falls through
      case 'rules/disable':
        for (const op of body.operations) this.rule(body.service_principal, op, path === 'rules/enable' ? 'enabled' : 'disabled');
        return ok({ rules: this.wireRules(), revision: String(this.revision) });
      case 'grants': {
        const found = this.grants.filter(
          (g) =>
            (!q.get('service_principal') || g.service_principal === q.get('service_principal')) &&
            (!q.get('operation') || g.operation === q.get('operation')) &&
            (!q.get('team_id') || g.team_id === q.get('team_id')) &&
            (q.get('include_revoked') === 'true' || g.state.endsWith('ACTIVE')),
        );
        const from = Number(q.get('page_token') ?? 0);
        const to = from + Number(q.get('limit') ?? 100);
        return ok({ grants: found.slice(from, to), ...(to < found.length ? { next_page_token: String(to) } : {}) });
      }
      case 'grants/revoke': {
        const is = (g: WireGrant) => g.service_principal === body.service_principal && g.operation === body.operation && g.team_id === body.team_id;
        this.revoke(is);
        return ok({ grant: this.grants.find(is) });
      }
      case 'grants/bulk-revoke':
        return ok({
          revoked_count: this.revoke(
            (g) => g.service_principal === body.service_principal && body.operations.includes(g.operation) && (body.all_teams || body.team_ids.includes(g.team_id)),
          ),
        });
    }
    return { status: 404, body: {} };
  }
}
