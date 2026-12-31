// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { SharkfinError, type Channel, type SetupGrant, type SetupGrantRule, type SetupGrantRules } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { newClickId } from '../lib/card-action';
import { formatLocalizedTimestamp } from '../lib/date';
import { voidEvents } from '../lib/void-events';
import { ConfirmDialog, Problem, type Confirmation } from './settings-parts';

const PAGE = 50;
/** How many teams the Team filter suggests. */
const TEAMS_SUGGESTED = 20;
const BULK_REVOKE = {
  title: 'Revoke matching automatic grants?',
  text: 'Manual grants are not affected. Turn the rule off first if you also want to stop grants for new teams.',
};
const OPERATION_LABELS: Record<string, string> = {
  'sharkfin:provisioning:channel_preview': 'Channel preview',
  'sharkfin:provisioning:channel_create': 'Channel create',
  'sharkfin:provisioning:channel_archive': 'Channel archive',
};
const operationLabel = (operation: string) => OPERATION_LABELS[operation] ?? operation;

const OFF = { label: 'Off', color: 'default' } as const;
/** A state that this version doesn't know grants nothing, so it counts as off. */
const ruleBadge = (rule?: SetupGrantRule) =>
  rule?.state === 'enabled'
    ? ({ label: 'Active', color: 'success' } as const)
    : rule?.state === 'suspended'
      ? ({ label: 'Suspended', color: 'warning' } as const)
      : OFF;

const grantKey = (g: SetupGrant) => JSON.stringify([g.servicePrincipal, g.operation, g.teamId]);

/** The server's own reason: a sentence in a ProvisioningError, or plain text. */
function reason(err: unknown): string {
  const again = 'Please try again.';
  if (!(err instanceof SharkfinError)) return again;
  if (typeof err.body?.message === 'string') return err.body.message;
  return err.serverMessage.replace(/^HTTP \d+:\s*/, '').trim() || again;
}

/**
 * The rules that give services permissions in newly created teams, and the grants they issued. For policy
 * administrators only: the server refuses everyone else, and the dialog then has no such tab.
 */
export function SetupGrantsSettings(props: {
  /** The names of the services that have signed in. */
  services: string[];
  /** For the names of teams: a grant has only an ID. */
  channels: Channel[];
}) {
  const [rules, setRules] = createSignal<SetupGrantRules | null>(null);
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  /** The chosen service, or null until someone chooses. */
  const [chosen, setChosen] = createSignal<string | null>(null);
  const [operation, setOperation] = createSignal('');
  const [team, setTeam] = createSignal('');
  const [teamQuery, setTeamQuery] = createSignal('');
  const [withRevoked, setWithRevoked] = createSignal(true);
  const [grants, setGrants] = createSignal<SetupGrant[] | null>(null);
  const [nextPage, setNextPage] = createSignal<string | undefined>(undefined);
  const [loading, setLoading] = createSignal(false);
  const [selected, setSelected] = createSignal<ReadonlyMap<string, SetupGrant>>(new Map());
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  let gone = false;
  let ruleLoads = 0;
  let grantLoads = 0;

  async function loadRules() {
    const mine = ++ruleLoads;
    try {
      const got = await getClient().setupGrantRules();
      if (!gone && mine === ruleLoads) setRules(got);
    } catch (err) {
      if (!gone && mine === ruleLoads) setError(reason(err));
    }
  }

  const service = createMemo(() => {
    const picked = chosen();
    if (picked !== null) return picked;
    const all = rules()?.rules ?? [];
    return (all.find((r) => r.state === 'suspended') ?? all[0])?.servicePrincipal ?? props.services[0] ?? '';
  });
  const services = createMemo(() => [...new Set([...(rules()?.rules ?? []).map((r) => r.servicePrincipal), ...props.services])].sort());
  const operations = () => rules()?.operations ?? [];
  const ruleOf = (op: string) => rules()?.rules.find((r) => r.servicePrincipal === service() && r.operation === op);
  const suspended = () => operations().some((op) => ruleOf(op)?.state === 'suspended');

  const teamNames = createMemo(() => new Map(props.channels.flatMap((c) => (c.team ? [[c.team.id, c.team.name] as const] : []))));
  const teamName = (id: string) => teamNames().get(id) ?? id;
  const teamsFound = createMemo(() => {
    const q = teamQuery().trim().toLowerCase();
    if (!q) return [];
    return [...teamNames()].filter(([id, name]) => id.toLowerCase().includes(q) || name.toLowerCase().includes(q)).slice(0, TEAMS_SUGGESTED);
  });

  const filter = createMemo(() => ({
    servicePrincipal: service() || undefined,
    operation: operation() || undefined,
    teamId: team() || undefined,
    includeRevoked: withRevoked(),
  }));

  async function loadGrants(pageToken?: string) {
    const mine = ++grantLoads;
    setLoading(true);
    if (!pageToken) setSelected(new Map());
    try {
      const page = await getClient().setupGrants({ ...filter(), limit: PAGE, pageToken });
      if (gone || mine !== grantLoads) return;
      setGrants((shown) => (pageToken ? [...(shown ?? []), ...page.grants] : page.grants));
      setNextPage(page.nextPageToken);
    } catch (err) {
      if (!gone && mine === grantLoads) setError(reason(err));
    } finally {
      if (!gone && mine === grantLoads) setLoading(false);
    }
  }
  createEffect(
    // The rules decide which service is shown first.
    () => (rules() ? JSON.stringify(filter()) : ''),
    (wanted) => {
      if (!wanted) return;
      setGrants(null);
      setNextPage(undefined);
      void loadGrants();
    },
  );

  const reload = () => {
    void loadRules();
    if (rules()) void loadGrants();
  };
  onSettled(() => {
    void loadRules();
    getClient().on('reconnect', reload);
  });
  onCleanup(() => {
    gone = true;
    getClient().off('reconnect', reload);
  });

  async function turn(op: string, on: boolean) {
    const now = rules();
    if (!now || !service() || busy()) return;
    setBusy(true);
    setError('');
    const change = { idempotencyKey: newClickId(), servicePrincipal: service(), operations: [op] };
    try {
      if (on) await getClient().enableSetupGrants(change, now.revision);
      else await getClient().disableSetupGrants(change);
    } catch (err) {
      if (!gone) setError(reason(err));
    }
    // After a failure too: someone else may have changed the rules, or only the answer was lost.
    if (!gone) await loadRules();
    if (!gone) setBusy(false);
  }

  const describe = (g: SetupGrant) => `${g.servicePrincipal} · ${operationLabel(g.operation)} · ${teamName(g.teamId)}`;

  function askRevoke(grant: SetupGrant) {
    setAsked({
      ...BULK_REVOKE,
      detail: describe(grant),
      action: 'Revoke',
      run: async () => {
        let revoked: SetupGrant;
        try {
          revoked = await getClient().revokeSetupGrant(grant.servicePrincipal, grant.operation, grant.teamId);
        } catch (err) {
          throw new Error(reason(err));
        }
        // In its place, so that the pages below it stay.
        const key = grantKey(grant);
        setGrants((shown) => shown?.map((g) => (grantKey(g) === key ? revoked : g)) ?? null);
        select(grant, false);
        await loadRules();
      },
    });
  }

  /** Revokes, and then shows what the server has, whether or not all of it worked. */
  function askBulk(action: string, detail: string, run: () => Promise<unknown>) {
    setAsked({
      ...BULK_REVOKE,
      detail,
      action,
      run: async () => {
        try {
          await run();
        } catch (err) {
          throw new Error(reason(err));
        } finally {
          if (!gone) await Promise.all([loadRules(), loadGrants()]);
        }
      },
    });
  }

  function askRevokeSelected() {
    const picked = [...selected().values()];
    // One request takes every given operation in every given team, so each operation is a request of its own.
    const groups = new Map<string, SetupGrant[]>();
    for (const g of picked) {
      const key = JSON.stringify([g.servicePrincipal, g.operation]);
      groups.set(key, [...(groups.get(key) ?? []), g]);
    }
    const detail = [...groups.values()]
      .map((g) => `${g[0]!.servicePrincipal} · ${operationLabel(g[0]!.operation)} · ${g.length === 1 ? teamName(g[0]!.teamId) : `${g.length} teams`}`)
      .join('\n');
    askBulk('Revoke selected', detail, async () => {
      for (const g of groups.values()) {
        await getClient().bulkRevokeSetupGrants(g[0]!.servicePrincipal, [g[0]!.operation], g.map((x) => x.teamId));
      }
    });
  }

  /** The operations that Revoke all takes, by the filter. */
  const matching = () => (operation() ? [operation()] : operations());
  const canRevokeAll = () =>
    Boolean(service()) &&
    (team() ? Boolean(grants()?.some((g) => g.state === 'active')) : matching().some((op) => (ruleOf(op)?.activeGrantCount ?? 0) > 0));
  function askRevokeAll() {
    const [who, ops, teamId] = [service(), matching(), team()];
    askBulk('Revoke all', `${who} · ${ops.map(operationLabel).join(', ')} · ${teamId ? teamName(teamId) : 'All teams'}`, () =>
      getClient().bulkRevokeSetupGrants(who, ops, teamId ? [teamId] : 'all'),
    );
  }

  function select(grant: SetupGrant, on: boolean) {
    setSelected((prev) => {
      const next = new Map(prev);
      if (on) next.set(grantKey(grant), grant);
      else next.delete(grantKey(grant));
      return next;
    });
  }

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">Setup grants</h4>
      <div class="sf-settings__desc">
        Allow trusted services to set up channels for newly created teams. Turning a rule off stops new grants only;
        existing grants keep working until you revoke them.
      </div>
      <Problem text={error()} />
      <Show when={rules()} fallback={<Show when={!error()}><void-skeleton shape="text" /></Show>}>
        <void-field label="Service">
          <void-combobox
            size="sm"
            name="setup_grant_service"
            allow-custom
            value={service()}
            ref={voidEvents('void-combobox', {
              'void-change': (e) => {
                setError('');
                setChosen(e.detail.value.trim());
              },
            })}
          >
            <void-combobox-content>
              <For each={services()}>{(name) => <void-option value={name}>{name}</void-option>}</For>
            </void-combobox-content>
          </void-combobox>
        </void-field>

        <Show when={suspended()}>
          <void-alert color="warning">
            <void-alert-description>
              Automatic grants paused because team history changed. Review existing grants and turn the rule on again to resume.
            </void-alert-description>
          </void-alert>
        </Show>

        <void-card variant="bordered">
          <void-card-body>
            <div class="sf-directory__list" role="list" aria-label="Setup grants">
              <For each={operations()}>
                {(op) => {
                  const on = () => ruleOf(op)?.state === 'enabled';
                  const action = () => (on() ? 'Turn off' : 'Turn on');
                  return (
                    <div class="sf-directory__row" role="listitem" data-setup-rule={op}>
                      <span class="sf-directory__text">
                        <span class="sf-directory__name">{operationLabel(op)}</span>
                        <Show when={ruleBadge(ruleOf(op)) !== OFF && ruleOf(op)}>
                          {(rule) => (
                            <span class="sf-muted">
                              {`Cutoff ${rule().optInAfterSeq}`}
                              {rule().updatedBy ? ` · ${rule().updatedBy}` : ''}
                              {' · '}
                              <time datetime={rule().updatedAt}>{formatLocalizedTimestamp(rule().updatedAt)}</time>
                            </span>
                          )}
                        </Show>
                      </span>
                      <span class="sf-directory__actions">
                        <void-badge
                          size="sm"
                          variant="outline"
                          color={ruleBadge(ruleOf(op)).color}
                          class={ruleBadge(ruleOf(op)) === OFF ? 'sf-setup-grants__inactive' : undefined}
                        >
                          {ruleBadge(ruleOf(op)).label}
                        </void-badge>
                        <void-button
                          size="sm"
                          variant="outline"
                          aria-label={`${action()}: ${operationLabel(op)}`}
                          disabled={busy() || !service() || undefined}
                          ref={voidEvents('void-button', { 'void-click': () => void turn(op, !on()) })}
                        >
                          {action()}
                        </void-button>
                      </span>
                    </div>
                  );
                }}
              </For>
            </div>
          </void-card-body>
        </void-card>

        <void-card variant="bordered">
          <void-card-body>
            <void-stack gap="inside">
              <div class="sf-setup-grants__filter">
                <void-field label="Operation">
                  <void-select
                    size="sm"
                    aria-label="Operation"
                    value={operation()}
                    ref={voidEvents('void-select', { 'void-change': (e) => setOperation(e.detail.value) })}
                  >
                    <select value={operation()}>
                      <option value="">All</option>
                      <For each={operations()}>{(op) => <option value={op}>{operationLabel(op)}</option>}</For>
                    </select>
                  </void-select>
                </void-field>
                <void-field label="Team">
                  <void-combobox
                    size="sm"
                    name="setup_grant_team"
                    allow-custom
                    manual
                    value={team()}
                    ref={voidEvents('void-combobox', {
                      'void-input': (e) => setTeamQuery(e.detail.value),
                      'void-change': (e) => setTeam(e.detail.value.trim()),
                    })}
                  >
                    <void-combobox-content>
                      <For each={teamsFound()}>{([id, name]) => <void-option value={id}>{name}</void-option>}</For>
                    </void-combobox-content>
                  </void-combobox>
                </void-field>
                <void-field label="Status">
                  <void-select
                    size="sm"
                    aria-label="Status"
                    value={withRevoked() ? 'all' : 'active'}
                    ref={voidEvents('void-select', { 'void-change': (e) => setWithRevoked(e.detail.value === 'all') })}
                  >
                    <select value={withRevoked() ? 'all' : 'active'}>
                      <option value="all">All</option>
                      <option value="active">Active</option>
                    </select>
                  </void-select>
                </void-field>
              </div>
              <void-actions>
                <void-button
                  size="sm"
                  variant="outline"
                  disabled={selected().size === 0 || undefined}
                  ref={voidEvents('void-button', { 'void-click': askRevokeSelected })}
                >
                  Revoke selected
                </void-button>
                <void-button
                  size="sm"
                  variant="outline"
                  disabled={!canRevokeAll() || undefined}
                  ref={voidEvents('void-button', { 'void-click': askRevokeAll })}
                >
                  Revoke all
                </void-button>
              </void-actions>

              <Show when={loading() && !grants()}>
                <void-skeleton shape="text" />
              </Show>
              <Show when={grants()?.length === 0}>
                <div class="sf-muted">
                  {operation() || team() || !withRevoked() ? 'No matches' : 'No automatic setup grants have been issued.'}
                </div>
              </Show>
              <div class="sf-directory__list" role="list" aria-label="Automatic grants">
                <For each={grants() ?? []} keyed={grantKey}>
                  {(grant) => (
                    <div class="sf-directory__row" role="listitem" data-setup-grant={`${grant().operation} ${grant().teamId}`}>
                      <Show when={grant().state === 'active'}>
                        <void-checkbox
                          aria-label={describe(grant())}
                          checked={selected().has(grantKey(grant())) || undefined}
                          ref={voidEvents('void-checkbox', { 'void-change': (e) => select(grant(), e.detail.checked) })}
                        />
                      </Show>
                      <span class="sf-directory__text">
                        <span class="sf-directory__name">{teamName(grant().teamId)}</span>
                        <span class="sf-muted">
                          {`${grant().servicePrincipal} · ${operationLabel(grant().operation)}`}
                          <Show when={teamNames().has(grant().teamId)}>
                            {' · '}
                            <code>{grant().teamId}</code>
                          </Show>
                        </span>
                      </span>
                      <span class="sf-directory__actions">
                        <void-badge
                          size="sm"
                          variant="outline"
                          color={grant().state === 'active' ? 'success' : 'default'}
                          class={grant().state === 'active' ? undefined : 'sf-setup-grants__inactive'}
                        >
                          {grant().state === 'active' ? 'Active' : 'Revoked'}
                        </void-badge>
                        <Show when={grant().state === 'active'}>
                          <void-button
                            size="sm"
                            variant="outline"
                            aria-label={`Revoke: ${describe(grant())}`}
                            ref={voidEvents('void-button', { 'void-click': () => askRevoke(grant()) })}
                          >
                            Revoke
                          </void-button>
                        </Show>
                      </span>
                    </div>
                  )}
                </For>
              </div>
              <Show when={nextPage()}>
                {(token) => (
                  <void-button
                    class="sf-settings__choice"
                    size="sm"
                    variant="outline"
                    disabled={loading() || undefined}
                    ref={voidEvents('void-button', { 'void-click': () => void loadGrants(token()) })}
                  >
                    Show more
                  </void-button>
                )}
              </Show>
            </void-stack>
          </void-card-body>
        </void-card>
      </Show>
      <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
    </void-stack>
  );
}
