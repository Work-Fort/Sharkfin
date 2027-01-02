// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import type { Message, User } from '@workfort/sharkfin-client';
import { formatFullTimestamp } from '../lib/date';
import { buildMessagePermalink, formatMessageReference } from '../lib/deeplink';
import { IdentityBadge } from './identity-badge';
import { SenderAvatar } from './sender-avatar';
import { CustomEmoji } from './custom-emoji';
import { voidEvents } from '../lib/void-events';

interface MessageInfoPanelProps {
  channel: string;
  /** Live message from the store; undefined once it is no longer loaded. */
  message?: Message;
  /** Live record of who sent it, if listed. */
  sender?: User;
  currentUsername?: string;
  onClose: () => void;
}

/**
 * Right-side Message Info drawer (#sharkfin#3027). Mirrors the channel
 * sidebar and narrows the timeline while open. Shows the full, unclipped
 * reaction list plus message metadata; new sections can be added here as
 * Sharkfin grows more per-message detail.
 */
export function MessageInfoPanel(props: MessageInfoPanelProps) {
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape' && !e.defaultPrevented) props.onClose();
  };
  onSettled(() => {
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  });

  return (
    <aside class="sf-msg-info" aria-label="Message info">
      <div class="sf-msg-info__head">
        <h2 class="sf-msg-info__title">Message info</h2>
        <void-spacer />
        <void-button
          class="sf-msg-info__close"
          size="sm"
          variant="ghost"
          aria-label="Close message info"
          title="Close (Esc)"
          ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}
        >
          ×
        </void-button>
      </div>
      <Show
        when={props.message}
        fallback={<div class="sf-msg-info__empty sf-muted">This message is no longer loaded.</div>}
      >
        {(msg) => (
          <MessageInfoDetails channel={props.channel} message={msg()} sender={props.sender} currentUsername={props.currentUsername} />
        )}
      </Show>
    </aside>
  );
}

interface MessageInfoDetailsProps {
  channel: string;
  message: Message;
  sender?: User;
  currentUsername?: string;
}

/** What Message Info says about a message, in its side panel and in the message drawer on touch screens. */
export function MessageInfoDetails(props: MessageInfoDetailsProps) {
  const [copied, setCopied] = createSignal<'link' | 'ref' | null>(null);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;

  // A memo, so only a different message (not a new copy of the same one) resets the feedback.
  const messageId = createMemo(() => props.message.id);
  createEffect(
    () => messageId(),
    () => {
      clearTimeout(copiedTimer);
      setCopied(null);
    },
    { defer: true },
  );
  onCleanup(() => clearTimeout(copiedTimer));

  const messageRef = () => ({ seq: props.message.seq || undefined, id: props.message.id });
  const permalink = () =>
    props.message.id != null ? buildMessagePermalink(props.channel, messageRef()) : '';
  const totalReactors = () => new Set((props.message.reactions ?? []).flatMap((g) => g.users)).size;

  function copy(kind: 'link' | 'ref', value: string) {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(value).catch(() => {});
    }
    clearTimeout(copiedTimer);
    setCopied(kind);
    copiedTimer = setTimeout(() => setCopied((cur) => (cur === kind ? null : cur)), 1500);
  }

  return (
    <div class="sf-msg-info__body">
      <section class="sf-msg-info__section" aria-label="Sender">
        <h3 class="sf-msg-info__label">From</h3>
        <div class="sf-msg-info__sender">
          <SenderAvatar size="sm" username={props.message.from} type={props.message.fromType} user={props.sender} />
          <span class="sf-msg-info__sender-name">{props.message.from}</span>
          <IdentityBadge type={props.message.fromType} showUsers />
        </div>
      </section>

      <section class="sf-msg-info__section" aria-label="Sent">
        <h3 class="sf-msg-info__label">Sent</h3>
        <time class="sf-msg-info__time" datetime={props.message.sentAt}>
          {formatFullTimestamp(props.message.sentAt) || props.message.sentAt}
        </time>
        <div class="sf-msg-info__mono sf-muted">{props.message.sentAt}</div>
      </section>

      <Show when={props.message.id != null}>
        <section class="sf-msg-info__section" aria-label="Reference">
          <h3 class="sf-msg-info__label">Reference</h3>
          <div class="sf-msg-info__mono">
            {formatMessageReference(props.channel, messageRef())}
          </div>
          <Show when={props.message.seq}>
            <div class="sf-msg-info__mono sf-muted" aria-label="Global message id">
              id {props.message.id}
            </div>
          </Show>
          <div class="sf-msg-info__actions">
            <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => copy('link', permalink()) })}>
              {copied() === 'link' ? 'Copied' : 'Copy link'}
            </void-button>
            <void-button
              size="sm"
              variant="ghost"
              ref={voidEvents('void-button', {
                'void-click': () => copy('ref', formatMessageReference(props.channel, messageRef())),
              })}
            >
              {copied() === 'ref' ? 'Copied' : 'Copy reference'}
            </void-button>
          </div>
        </section>
      </Show>

      <section class="sf-msg-info__section" aria-label="Reactions">
        <h3 class="sf-msg-info__label">
          Reactions
          <Show when={totalReactors() > 0}>
            <span class="sf-msg-info__count">
              {' '}· {totalReactors()} {totalReactors() === 1 ? 'person' : 'people'}
            </span>
          </Show>
        </h3>
        <Show
          when={(props.message.reactions?.length ?? 0) > 0}
          fallback={<div class="sf-muted sf-msg-info__none">No reactions yet.</div>}
        >
          <For each={props.message.reactions ?? []}>
            {(group) => (
              <div class="sf-msg-info__reaction" aria-label={`${group.emoji} reacted by ${group.users.length}`}>
                <div class="sf-msg-info__reaction-head">
                  <span class="sf-msg-info__emoji" aria-hidden="true">
                    <Show when={group.customEmoji} fallback={group.emoji}>
                      {(ref) => <CustomEmoji picture={ref()} fallbackName={group.emoji.replace(/^:|:$/g, '')} />}
                    </Show>
                  </span>
                  <span class="sf-msg-info__count">{group.users.length}</span>
                </div>
                <ul class="sf-msg-info__users">
                  <For each={group.users}>
                    {(user) => (
                      <li class="sf-msg-info__user">
                        {user}
                        <Show when={user === props.currentUsername}>
                          <span class="sf-muted"> (you)</span>
                        </Show>
                      </li>
                    )}
                  </For>
                </ul>
              </div>
            )}
          </For>
        </Show>
      </section>
    </div>
  );
}
