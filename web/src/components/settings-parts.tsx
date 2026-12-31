// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal } from 'solid-js';
import { voidEvents } from '../lib/void-events';

/** An error in a settings tab; nothing while there is none. */
export function Problem(props: { text: string }) {
  return (
    <Show when={props.text}>
      <void-alert color="error">
        <void-alert-description>{props.text}</void-alert-description>
      </void-alert>
    </Show>
  );
}

/** The button below a long list that is cut off. */
export function ShowMore(props: { shown: number; total: number; what: string; onMore: () => void }) {
  return (
    <Show when={props.total > props.shown}>
      <void-button
        class="sf-settings__choice"
        size="sm"
        variant="ghost"
        ref={voidEvents('void-button', { 'void-click': () => props.onMore() })}
      >
        {`Show more (${props.total - props.shown} more ${props.what})`}
      </void-button>
    </Show>
  );
}

/** A change to ask about first. `run` throws the text to show when it fails. */
export interface Confirmation {
  title: string;
  text: string;
  /** What exactly is changed, one per line. */
  detail?: string;
  action: string;
  run: () => Promise<void>;
}

export function ConfirmDialog(props: { asked: Confirmation | null; onClose: () => void }) {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  // Kept while the dialog closes.
  const shown = createMemo<Confirmation | null>((last) => props.asked ?? last ?? null);
  createEffect(
    () => props.asked,
    () => {
      setError('');
      setBusy(false);
    },
  );
  async function run() {
    const asked = props.asked;
    if (!asked || busy()) return;
    setBusy(true);
    setError('');
    try {
      await asked.run();
      if (props.asked === asked) props.onClose();
    } catch (err) {
      if (props.asked === asked) setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (props.asked === asked) setBusy(false);
    }
  }
  return (
    <void-dialog
      size="sm"
      class="sf-settings-confirm"
      open={props.asked ? true : undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>{shown()?.title}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Problem text={error()} />
          <div class="sf-settings__desc">{shown()?.text}</div>
          <Show when={shown()?.detail}>
            <div class="sf-settings-confirm__detail">{shown()?.detail}</div>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button
          variant="filled"
          color="error"
          disabled={busy() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void run() })}
        >
          {shown()?.action}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
