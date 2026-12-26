// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal } from 'solid-js';
import { getApiBaseUrl } from '../client';
import { voidEvents } from '../lib/void-events';

interface AffectedIdentity {
  username: string;
  type: string;
  role: string;
  deactivated?: boolean;
}

interface RightsDifference extends AffectedIdentity {
  new_role: string;
  gained: string[];
  lost: string[];
}

interface DatabaseOnlyRight extends AffectedIdentity {
  rights: string[];
}

/** GET /api/v1/admin/policy/activation: everyone's rights now, against those under the policy's own rules. */
interface PolicyActivationReport {
  active: boolean;
  can_activate: boolean;
  blocked?: string;
  revision: number;
  report_sha256: string;
  proposed_rules: unknown[];
  identities_compared: number;
  differences: RightsDifference[];
  database_only: DatabaseOnlyRight[];
}

interface PolicyActivationProps {
  /** Whether the settings are open. Each opening starts without old messages or a half-made decision. */
  open: boolean;
  /** Counts the loads of the policy: the report is loaded with each of them. 0 is none yet. */
  policyLoads: number;
  /** The policy was activated or deactivated: load it again. */
  onChanged: () => void;
}

const errorText = (err: unknown, fallback: string) => (err instanceof Error && err.message ? err.message : fallback);

function IdentityName(props: { identity: AffectedIdentity }) {
  return (
    <>
      <strong>{props.identity.username}</strong>
      <Show when={props.identity.deactivated}> (deactivated)</Show>
    </>
  );
}

export function PolicyActivation(props: PolicyActivationProps) {
  const [report, setReport] = createSignal<PolicyActivationReport | undefined>(undefined);
  const [loading, setLoading] = createSignal(false);
  // Why there is no report. A 409 is a policy that can't be activated yet, such as when none is saved.
  const [loadFailure, setLoadFailure] = createSignal<{ text: string; conflict: boolean } | undefined>(undefined);
  const [activationBusy, setActivationBusy] = createSignal(false);
  const [acceptDifferences, setAcceptDifferences] = createSignal(false);
  const [confirming, setConfirming] = createSignal(false);
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');

  let latestLoad = 0;
  let section: HTMLElement | undefined;

  const url = () => `${getApiBaseUrl()}/api/v1/admin/policy/activation`;
  const affected = () => (report()?.differences.length ?? 0) + (report()?.database_only.length ?? 0);
  const canActivate = () =>
    Boolean(report()?.can_activate) && !activationBusy() && (affected() === 0 || acceptDifferences());

  createEffect(
    () => props.open,
    () => {
      setAcceptDifferences(false);
      setConfirming(false);
      setError('');
      setStatus('');
    },
  );

  createEffect(
    () => props.policyLoads,
    (loads) => {
      if (loads > 0) void load();
    },
  );

  async function load() {
    if (typeof fetch !== 'function') return;
    const id = ++latestLoad;
    setLoading(true);
    try {
      const res = await fetch(url(), { credentials: 'same-origin' });
      if (!res.ok) {
        const text = (await res.text()).trim() || `HTTP ${res.status}`;
        if (id !== latestLoad) return;
        setLoadFailure({ text, conflict: res.status === 409 });
        setReport(undefined);
        setAcceptDifferences(false);
        return;
      }
      const data = (await res.json()) as Partial<PolicyActivationReport>;
      if (id !== latestLoad) return;
      const next: PolicyActivationReport = {
        active: Boolean(data.active),
        can_activate: Boolean(data.can_activate),
        blocked: data.blocked,
        revision: data.revision ?? 0,
        report_sha256: data.report_sha256 ?? '',
        proposed_rules: data.proposed_rules ?? [],
        identities_compared: data.identities_compared ?? 0,
        differences: data.differences ?? [],
        database_only: data.database_only ?? [],
      };
      // What was accepted is the report that was shown, not a new one.
      if (next.report_sha256 !== report()?.report_sha256) setAcceptDifferences(false);
      if (!next.active) setConfirming(false);
      setLoadFailure(undefined);
      setReport(next);
    } catch (err) {
      if (id !== latestLoad) return;
      setLoadFailure({ text: errorText(err, 'Failed to load the activation preview.'), conflict: false });
      setReport(undefined);
      setAcceptDifferences(false);
    } finally {
      if (id === latestLoad) setLoading(false);
    }
  }

  function refresh() {
    setError('');
    setStatus('');
    void load();
  }

  async function change(init: RequestInit, done: (revision: number | string) => string, failed: string) {
    setActivationBusy(true);
    setError('');
    setStatus('');
    try {
      const res = await fetch(url(), { credentials: 'same-origin', ...init });
      if (!res.ok) throw new Error((await res.text()).trim() || `${failed} (HTTP ${res.status})`);
      const data = (await res.json()) as { revision?: number };
      setAcceptDifferences(false);
      setStatus(done(data.revision ?? '?'));
      props.onChanged();
    } catch (err) {
      setError(errorText(err, failed));
      // The refusal may be about a report that is out of date.
      await load();
    } finally {
      setConfirming(false);
      setActivationBusy(false);
    }
  }

  function activate() {
    const shown = report();
    if (!shown || shown.active || !canActivate()) return;
    void change(
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          base_revision: shown.revision,
          report_sha256: shown.report_sha256,
          accept_differences: acceptDifferences(),
        }),
      },
      (revision) => `Unified policy activated at revision v${revision}.`,
      'Failed to activate the policy.',
    );
  }

  function deactivate() {
    if (activationBusy()) return;
    void change(
      { method: 'DELETE' },
      () => 'Unified policy deactivated. The database roles decide again.',
      'Failed to deactivate the policy.',
    );
  }

  /** Opens or closes the confirmation, whose buttons replace the one that has the focus. */
  function askToDeactivate(ask: boolean) {
    setConfirming(ask);
    setTimeout(() => section?.querySelector<HTMLElement>(`[data-action="${ask ? 'keep-active' : 'deactivate'}"]`)?.focus());
  }

  return (
    <section
      class="sf-policy-activation"
      aria-label="Policy activation"
      ref={(el: HTMLElement) => {
        section = el;
      }}
    >
      <void-stack gap="inside">
        <h4 class="sf-settings__section-title">Policy Activation</h4>

        <Show when={loading() && !report()}>
          <void-skeleton shape="text" />
        </Show>

        <Show when={loadFailure()}>
          {(failure) => (
            <void-alert color={failure().conflict ? 'info' : 'error'}>
              <void-alert-description>{failure().text}</void-alert-description>
            </void-alert>
          )}
        </Show>

        <Show when={report()}>
          {(shown) => (
            <>
              <div class="sf-policy__meta">
                <void-badge size="sm" color={shown().active ? 'success' : 'warning'}>
                  {shown().active ? 'Unified policy active' : 'Unified policy inactive'}
                </void-badge>
              </div>

              <dl class="sf-policy-activation__facts">
                <div>
                  <dt>Policy revision</dt>
                  <dd>{`v${shown().revision}`}</dd>
                </div>
                <div>
                  <dt>Identities compared</dt>
                  <dd>{shown().identities_compared}</dd>
                </div>
                <div>
                  <dt>Rights differences</dt>
                  <dd>{shown().differences.length}</dd>
                </div>
                <div>
                  <dt>Database-only rights</dt>
                  <dd>{shown().database_only.length}</dd>
                </div>
                <Show when={shown().proposed_rules.length > 0}>
                  <div>
                    <dt>Rules added on activation</dt>
                    <dd>{shown().proposed_rules.length}</dd>
                  </div>
                </Show>
                <div class="sf-policy-activation__checksum">
                  <dt>Report checksum</dt>
                  <dd class="sf-policy-activation__sha">{shown().report_sha256}</dd>
                </div>
              </dl>

              <Show when={!shown().active && shown().blocked}>
                <void-alert color="info">
                  <void-alert-description>{shown().blocked}</void-alert-description>
                </void-alert>
              </Show>

              <Show when={shown().database_only.length > 0}>
                <void-alert color="warning">
                  <void-alert-description>
                    <p class="sf-policy-activation__lead">
                      These identities are administrators or have protected rights only through a database role, not through the policy:
                    </p>
                    <div class="sf-policy-activation__list" role="region" aria-label="Database-only rights" tabindex="0">
                      <ul>
                        <For each={shown().database_only}>
                          {(identity) => (
                            <li>
                              <IdentityName identity={identity} /> ({identity.role}): {identity.rights.join(', ')}
                            </li>
                          )}
                        </For>
                      </ul>
                    </div>
                  </void-alert-description>
                </void-alert>
              </Show>

              <Show when={shown().differences.length > 0}>
                <div class="sf-settings__desc">
                  {shown().active
                    ? 'Rights under the policy that differ from the database roles:'
                    : 'Rights that change when the policy is activated:'}
                </div>
                <div
                  class="sf-policy-activation__list sf-policy-activation__list--framed"
                  role="region"
                  aria-label="Rights differences"
                  tabindex="0"
                >
                  <ul>
                    <For each={shown().differences}>
                      {(identity) => (
                        <li>
                          <IdentityName identity={identity} />
                          <Show when={identity.role !== identity.new_role}>
                            <span class="sf-policy-activation__role">{` ${identity.role} → ${identity.new_role}`}</span>
                          </Show>
                          <Show when={identity.gained.length > 0}>
                            <div>Gained: {identity.gained.join(', ')}</div>
                          </Show>
                          <Show when={identity.lost.length > 0}>
                            <div>Lost: {identity.lost.join(', ')}</div>
                          </Show>
                        </li>
                      )}
                    </For>
                  </ul>
                </div>
              </Show>

              <Show when={!shown().active && affected() > 0}>
                <void-checkbox
                  checked={acceptDifferences() || undefined}
                  disabled={activationBusy() || undefined}
                  ref={voidEvents('void-checkbox', { 'void-change': (e) => setAcceptDifferences(e.detail.checked) })}
                >
                  Accept rights differences and activate
                </void-checkbox>
              </Show>
            </>
          )}
        </Show>

        <Show when={error()}>
          <void-alert color="error">
            <void-alert-description>{error()}</void-alert-description>
          </void-alert>
        </Show>

        <Show when={status()}>
          <void-alert color="success">
            <void-alert-description>{status()}</void-alert-description>
          </void-alert>
        </Show>

        <Show when={report()?.active && confirming()}>
          <void-alert color="warning">
            <void-alert-description>
              Deactivate the unified policy? The database roles decide again. Roles that activation took away are not given back.
            </void-alert-description>
          </void-alert>
        </Show>

        <void-actions>
          <void-button
            size="sm"
            variant="outline"
            disabled={loading() || activationBusy() || undefined}
            ref={voidEvents('void-button', { 'void-click': refresh })}
          >
            Refresh preview
          </void-button>
          <Show when={report() && !report()!.active}>
            <void-button
              size="sm"
              variant="filled"
              disabled={!canActivate() || undefined}
              ref={voidEvents('void-button', { 'void-click': activate })}
            >
              Activate Policy
            </void-button>
          </Show>
          <Show when={report()?.active && !confirming()}>
            <void-button
              size="sm"
              variant="outline"
              color="error"
              data-action="deactivate"
              disabled={activationBusy() || undefined}
              ref={voidEvents('void-button', { 'void-click': () => askToDeactivate(true) })}
            >
              Deactivate Policy
            </void-button>
          </Show>
          <Show when={report()?.active && confirming()}>
            <void-button
              size="sm"
              variant="outline"
              data-action="keep-active"
              disabled={activationBusy() || undefined}
              ref={voidEvents('void-button', { 'void-click': () => askToDeactivate(false) })}
            >
              Cancel
            </void-button>
            <void-button
              size="sm"
              variant="filled"
              color="error"
              disabled={activationBusy() || undefined}
              ref={voidEvents('void-button', { 'void-click': deactivate })}
            >
              Confirm Deactivate
            </void-button>
          </Show>
        </void-actions>
      </void-stack>
    </section>
  );
}
