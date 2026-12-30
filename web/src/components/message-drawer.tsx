// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import type { Message, ReactionSelector } from '@workfort/sharkfin-client';
import { buildMessagePermalink, formatReplyReference, parseReplyTo, repliesGoElsewhere, type DeepLinkTarget } from '../lib/deeplink';
import { QUICK_REACTIONS } from '../lib/reactions';
import { voidEvents } from '../lib/void-events';
import type { CustomMediaStore } from '../stores/custom-media';
import { EmojiPicker, pickedSelector } from './custom-picker';
import { MessageInfoDetails } from './message-info-panel';

interface MessageDrawerProps {
  open: boolean;
  /** The message pressed. Stays set while the drawer slides out. */
  message?: Message;
  /** The channel the message is in. */
  channel?: string;
  currentUsername?: string;
  canReact?: boolean;
  onToggleReaction?: (messageId: number, emoji: ReactionSelector) => void;
  /** The custom emojis to react with. */
  customMedia?: CustomMediaStore;
  onInsertReference?: (ref: string) => void;
  /** Lists the later messages that link to this one. */
  onShowReferences?: (messageId: number) => void;
  /** Latest feed: offers to open the message in its channel. */
  onViewInChannel?: (target: DeepLinkTarget) => void;
  onClose: () => void;
}

type Tab = 'react' | 'actions' | 'info';

/** How long "Copied" is read before the drawer goes away. */
const COPIED_MS = 700;

/**
 * What the action bar and Message Info offer, for fingers: opened by a long press on a message, from the bottom of the
 * screen (#sharkfin#2513).
 */
export function MessageDrawer(props: MessageDrawerProps) {
  const canReact = () => Boolean(props.canReact && props.onToggleReaction && props.message?.id != null);
  const [chosenTab, setChosenTab] = createSignal<Tab | null>(null);
  const tab = (): Tab => {
    const chosen = chosenTab() ?? 'react';
    return chosen === 'react' && !canReact() ? 'actions' : chosen;
  };
  const [copied, setCopied] = createSignal<'text' | 'link' | null>(null);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(copiedTimer));

  const openMessage = createMemo(() => (props.open ? props.message?.id : undefined));
  createEffect(
    () => openMessage(),
    (id) => {
      clearTimeout(copiedTimer);
      if (id === undefined) return;
      setCopied(null);
      setChosenTab(null);
    },
  );

  const messageRef = () => ({ seq: props.message?.seq || undefined, id: props.message?.id });
  const replyTo = createMemo(() => parseReplyTo(props.message?.metadata));

  function copy(kind: 'text' | 'link', value: string) {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(value).catch(() => {});
    }
    clearTimeout(copiedTimer);
    setCopied(kind);
    copiedTimer = setTimeout(() => props.onClose(), COPIED_MS);
  }

  /** Closes first: the drawer gives focus back as it goes, and the message box is to have it after that. */
  function closeThen(action: () => void) {
    props.onClose();
    setTimeout(action);
  }

  function reply(targets?: string[]) {
    const { message, channel, onInsertReference } = props;
    if (!message || !channel || !onInsertReference) return;
    const reference = formatReplyReference(message.from, channel, messageRef(), targets);
    closeThen(() => onInsertReference(reference));
  }

  const action = (label: () => string, run: () => void) => (
    <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': run })}>
      {label()}
    </void-button>
  );

  return (
    <void-drawer
      class="sf-msg-drawer"
      side="bottom"
      open={props.open || undefined}
      ref={voidEvents('void-drawer', {
        'void-close': (e) => {
          if (e.target === e.currentTarget) props.onClose();
        },
      })}
    >
      <void-drawer-title>{props.message ? `Message from ${props.message.from}` : 'Message'}</void-drawer-title>
      <void-drawer-body>
        <Show when={props.message}>
          {(msg) => (
            <void-tabs
              value={tab()}
              ref={voidEvents('void-tabs', {
                'void-change': (e) => {
                  // void-change bubbles: the emoji picker has tabs of its own.
                  if (e.target === e.currentTarget) setChosenTab(e.detail.value as Tab);
                },
              })}
            >
              <void-tabs-list>
                <Show when={canReact()}>
                  <void-tabs-trigger value="react">React</void-tabs-trigger>
                </Show>
                <void-tabs-trigger value="actions">Actions</void-tabs-trigger>
                <void-tabs-trigger value="info">Info</void-tabs-trigger>
              </void-tabs-list>
              <Show when={canReact()}>
                <void-tabs-content value="react">
                  <EmojiPicker
                    class="sf-msg-drawer__picker"
                    quick={QUICK_REACTIONS}
                    customMedia={props.customMedia}
                    onSelect={(picked) => {
                      const id = msg().id;
                      if (id == null) return;
                      props.onToggleReaction?.(id, pickedSelector(picked));
                      props.onClose();
                    }}
                  />
                </void-tabs-content>
              </Show>
              <void-tabs-content value="actions">
                <div class="sf-msg-drawer__actions">
                  <Show when={props.onInsertReference && props.channel}>
                    {action(() => 'Reply', () => reply(replyTo()))}
                    <Show when={repliesGoElsewhere(replyTo(), msg().from)}>
                      {action(() => `Reply to @${msg().from} only`, () => reply())}
                    </Show>
                  </Show>
                  <Show when={msg().body.trim() !== ''}>
                    {action(() => (copied() === 'text' ? 'Copied' : 'Copy text'), () => copy('text', msg().body))}
                  </Show>
                  <Show when={props.channel}>
                    {action(
                      () => (copied() === 'link' ? 'Copied' : 'Copy link'),
                      () => copy('link', buildMessagePermalink(props.channel!, messageRef())),
                    )}
                  </Show>
                  <Show when={props.onShowReferences && msg().seq && msg().id != null}>
                    {action(
                      () => 'References',
                      () => {
                        const id = msg().id!;
                        closeThen(() => props.onShowReferences?.(id));
                      },
                    )}
                  </Show>
                  <Show when={props.onViewInChannel && props.channel}>
                    {action(
                      () => 'View in channel',
                      () => {
                        const target = {
                          channel: props.channel!,
                          seq: messageRef().seq,
                          messageId: messageRef().seq ? undefined : msg().id,
                        };
                        closeThen(() => props.onViewInChannel?.(target));
                      },
                    )}
                  </Show>
                </div>
              </void-tabs-content>
              <void-tabs-content value="info">
                <MessageInfoDetails channel={props.channel ?? ''} message={msg()} currentUsername={props.currentUsername} />
              </void-tabs-content>
            </void-tabs>
          )}
        </Show>
      </void-drawer-body>
    </void-drawer>
  );
}
