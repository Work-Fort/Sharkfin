// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createSignal } from 'solid-js';
import type { Hold } from '@workfort/sharkfin-client';
import { describeActor } from '../lib/holds';
import { voidEvents } from '../lib/void-events';
import type { HoldRequest, HoldStore } from '../stores/holds';
import { HoldDetails } from './agent-hold';

const MAX_REASON = 500;

/** Asks why, then holds the agent. Outside the hover card, which closes when the pointer leaves it. */
export function AgentHoldDialog(props: { control: HoldStore }) {
  const [reason, setReason] = createSignal('');
  /** Flow answered for the target. Until then there is nothing to confirm. */
  const [checked, setChecked] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  /** The hold that was already open. */
  const [existing, setExisting] = createSignal<Hold | null>(null);
  const request = () => props.control.request();
  const close = () => props.control.cancelRequest();

  // Start afresh each time the dialog opens.
  createEffect(request, (req) => {
    if (!req) return;
    setReason('');
    setSaving(false);
    setError('');
    setExisting(null);
    setChecked(false);
    void check(req);
  });

  async function check(req: HoldRequest) {
    try {
      const hold = await props.control.check(req);
      if (request() !== req) return;
      setExisting(hold ?? null);
      setChecked(true);
    } catch (err) {
      if (request() === req) setError(err instanceof Error ? err.message : 'The hold could not be read.');
    }
  }

  async function confirm() {
    const req = request();
    if (!req || !checked() || saving()) return;
    setSaving(true);
    setError('');
    try {
      const { hold, created } = await props.control.hold(req, reason().trim());
      // The dialog may have been closed, or opened for another agent, meanwhile.
      if (request() !== req) return;
      if (created) close();
      else setExisting(hold);
    } catch (err) {
      if (request() === req) setError(err instanceof Error ? err.message : 'The hold failed.');
    } finally {
      if (request() === req) setSaving(false);
    }
  }

  return (
    <void-dialog
      size="sm"
      class="sf-hold-dialog"
      open={request() !== null || undefined}
      ref={voidEvents('void-dialog', { 'void-close': close })}
    >
      <void-dialog-title>Interrupt &amp; hold {request()?.username}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <Show
            when={existing()}
            fallback={
              <>
                <div class="sf-settings__desc">
                  <Show when={checked()} fallback={error() ? 'Nothing can be held until Workflows answers.' : 'Asking Workflows…'}>
                    Stops <strong>{request()?.target}</strong> and keeps it stopped until someone releases it.
                  </Show>
                </div>
                <void-field label="Reason">
                  <void-textarea
                    rows={2}
                    maxlength={MAX_REASON}
                    value={reason()}
                    ref={voidEvents('void-textarea', { 'void-input': (e) => setReason(e.detail.value) })}
                  />
                </void-field>
              </>
            }
          >
            {(hold) => (
              <>
                <void-alert color="warning">
                  <void-alert-description>
                    Already on hold by {describeActor(hold().actor)}. Nothing was changed.
                  </void-alert-description>
                </void-alert>
                <HoldDetails hold={hold()} />
              </>
            )}
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': close })}>
          {existing() ? 'Close' : 'Cancel'}
        </void-button>
        <Show when={!existing()}>
          <void-button
            variant="filled"
            color="error"
            disabled={!checked() || saving() || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void confirm() })}
          >
            {saving() ? 'Holding…' : <>Interrupt &amp; hold</>}
          </void-button>
        </Show>
      </void-dialog-actions>
    </void-dialog>
  );
}
