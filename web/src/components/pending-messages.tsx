// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, onCleanup } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { voidEvents } from '../lib/void-events';
import { getOutbox, hasHostOutbox, type OutboxItem } from '../stores/outbox';

interface PendingMessagesProps {
  items: readonly OutboxItem[];
  onCancel: (id: string) => void;
  onRetry: (id: string) => void;
  renderMessage: (item: OutboxItem) => JSX.Element;
}

/** Messages of yours the server doesn't have yet, each with its state and what you can do about it. */
export function PendingMessages(props: PendingMessagesProps) {
  const byId = createMemo(() => new Map(props.items.map((i) => [i.id, i])));
  const ids = createMemo(() => [...byId().keys()]);
  return (
    <For each={ids()}>
      {(id) => {
        const item = createMemo<OutboxItem>((last) => byId().get(id) ?? last!);
        const failed = () => item().status === 'failed';
        const label = () =>
          failed()
            ? `Failed to send: ${item().error || 'the server refused it'}`
            : item().status === 'sending'
              ? 'Sending…'
              : hasHostOutbox()
                ? "Not sent yet. Goes out when you're back online."
                : 'Not sent yet. Keep this page open.';
        return (
          <div class="sf-pending" data-pending={item().status}>
            {props.renderMessage(item())}
            <div class="sf-pending__bar">
              <void-badge class="sf-pending__status" size="sm" variant="outline" color={failed() ? 'error' : 'warning'} role="status">
                {label()}
              </void-badge>
              <Show when={failed()}>
                <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onRetry(id) })}>
                  Retry
                </void-button>
              </Show>
              <Show when={item().status !== 'sending'}>
                <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onCancel(id) })}>
                  Cancel
                </void-button>
              </Show>
            </div>
          </div>
        );
      }}
    </For>
  );
}

const RETRY_MS = 3000;

/** Calls `retry` every few seconds, and at once when the browser is back online, until unmounted. */
function retryWhileMounted(retry: () => Promise<unknown>): void {
  let busy = false;
  const run = () => {
    if (busy) return;
    busy = true;
    void retry().finally(() => (busy = false));
  };
  const timer = setInterval(run, RETRY_MS);
  window.addEventListener('online', run);
  onCleanup(() => {
    clearInterval(timer);
    window.removeEventListener('online', run);
  });
}

/**
 * Chat opened without a connection: there are no channels to show yet, only your unsent messages.
 * Keeps calling `retry` until its owner replaces this.
 */
export function OfflineStart(props: { retry: () => Promise<unknown> }) {
  retryWhileMounted(() => props.retry());
  const outbox = getOutbox();
  const items = () => outbox.items().filter((i) => i.sentId === undefined);
  return (
    <div class="sf-offline">
      <void-banner color="warning">
        <void-banner-description>Can't connect to Chat. Reconnecting…</void-banner-description>
      </void-banner>
      <Show when={items().length > 0}>
        <div class="sf-messages sf-offline__list">
          <PendingMessages
            items={items()}
            onCancel={outbox.cancel}
            onRetry={outbox.retry}
            renderMessage={(item) => (
              <div class="sf-offline__msg">
                <span class="sf-muted">{item.channel.startsWith('dm-') ? 'Direct message' : `#${item.channel}`}</span>
                <div class="sf-msg__text sf-offline__body">{item.body}</div>
              </div>
            )}
          />
        </div>
      </Show>
    </div>
  );
}
