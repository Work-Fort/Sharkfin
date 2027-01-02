// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, flush, onCleanup } from 'solid-js';
import type { Message, ReactionSelector, User } from '@workfort/sharkfin-client';
import { attachmentSummary } from '../lib/attachments';
import { formatTime } from '../lib/date';
import { buildMessagePermalink, formatReplyReference, parseReplyTo, repliesGoElsewhere, type DeepLinkTarget } from '../lib/deeplink';
import { flattenBlocks, flattenInlines, parseMarkdown } from '../lib/markdown';
import { hasLinkPreviews } from '../lib/link-previews';
import { QUICK_REACTIONS } from '../lib/reactions';
import { voidEvents } from '../lib/void-events';
import type { CustomMediaStore } from '../stores/custom-media';
import { EmojiPicker, pickedSelector } from './custom-picker';
import { MessageInfoDetails } from './message-info-panel';
import { SenderAvatar, senderName } from './sender-avatar';
import { TablerIcon, type TablerIconName } from './tabler-icon';

interface MessageDrawerProps {
  open: boolean;
  /** The message pressed. Stays set while the drawer slides out. */
  message?: Message;
  /** Live record of who sent it, if listed. */
  sender?: User;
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
  /** Removes the cards of the message's links for everyone. Offered only on the viewer's own message. */
  onRemovePreviews?: (messageId: number) => void;
  /** Latest feed: offers to open the message in its channel. */
  onViewInChannel?: (target: DeepLinkTarget) => void;
  onClose: () => void;
}

/** The panel opens first; the other two open from it, in the same drawer. */
type View = 'panel' | 'react' | 'info';

/** How long "Copied" is read before the drawer goes away. */
const COPIED_MS = 700;
/** How long the drawer takes to grow or shrink to another view. */
const RESIZE_MS = 200;

/** The message on one line: its text without Markdown, or its files when it has none. */
function previewOf(message: Message): string {
  const text = flattenInlines(flattenBlocks(parseMarkdown(message.body))).trim();
  return text || attachmentSummary(message.attachments);
}

/**
 * What the action bar and Message Info offer, for fingers: opened by a long press on a message, from the bottom of the
 * screen (#sharkfin#2513, #workfort-design#1094). Voidable's drawer closes itself on a swipe down.
 */
export function MessageDrawer(props: MessageDrawerProps) {
  let drawerEl: HTMLElement | undefined;
  const canReact = () => Boolean(props.canReact && props.onToggleReaction && props.message?.id != null);
  const [chosenView, setView] = createSignal<View>('panel');
  const view = (): View => (chosenView() === 'react' && !canReact() ? 'panel' : chosenView());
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
      setView('panel');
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

  /** Changes the view, with the drawer growing or shrinking to it and the focus on what the reader would use next. */
  function show(next: View) {
    const from = view();
    const surface = drawerEl?.shadowRoot?.querySelector('dialog');
    const before = surface?.getBoundingClientRect().height;
    setView(next);
    flush();
    drawerEl?.querySelector<HTMLElement>(next === 'panel' ? `[data-opens="${from}"]` : '.sf-msg-drawer__back')?.focus();
    const after = surface?.getBoundingClientRect().height;
    if (!surface?.animate || before === after || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    surface.animate({ height: [`${before}px`, `${after}px`] }, { duration: RESIZE_MS, easing: 'ease-out' });
  }

  function react(selector: ReactionSelector) {
    const id = props.message?.id;
    if (id == null) return;
    props.onToggleReaction?.(id, selector);
    props.onClose();
  }

  const reacted = (emoji: string) =>
    Boolean(
      props.currentUsername &&
        props.message?.reactions?.some((g) => !g.customEmoji && g.emoji === emoji && g.users.includes(props.currentUsername!)),
    );

  const action = (icon: TablerIconName, label: () => string, run: () => void, opens?: View | 'elsewhere') => (
    <void-button
      class="sf-msg-drawer__action"
      variant="ghost"
      data-opens={opens}
      ref={voidEvents('void-button', { 'void-click': run })}
    >
      <TablerIcon name={icon} class="sf-msg-drawer__icon" />
      <span class="sf-msg-drawer__label">{label()}</span>
      <Show when={opens}>
        <TablerIcon name="chevron-right" class="sf-msg-drawer__icon" />
      </Show>
    </void-button>
  );

  const panel = (msg: () => Message) => (
    <>
      <div class="sf-msg-drawer__preview">
        <SenderAvatar size="sm" username={msg().from} type={msg().fromType} user={props.sender} aria-hidden="true" />
        <div class="sf-msg-drawer__preview-text">
          <div class="sf-msg-drawer__preview-head">
            <span class="sf-msg-drawer__from">{senderName(msg().from, msg().fromType, props.sender)}</span>
            <time class="sf-msg-drawer__time" datetime={msg().sentAt}>
              {formatTime(msg().sentAt)}
            </time>
          </div>
          <div class="sf-msg-drawer__line">{previewOf(msg())}</div>
        </div>
      </div>
      <Show when={canReact()}>
        <div class="sf-msg-drawer__quick" role="group" aria-label="Quick reactions">
          <For each={QUICK_REACTIONS}>
            {(emoji) => (
              <void-reaction
                value={emoji}
                pressed={reacted(emoji) || undefined}
                ref={voidEvents('void-reaction', {
                  'void-change': (e) => {
                    // The message says what is pressed, once the server has answered.
                    e.preventDefault();
                    react(emoji);
                  },
                })}
              >
                {emoji}
              </void-reaction>
            )}
          </For>
          <void-button
            class="sf-msg-drawer__more"
            aria-label="Add reaction"
            data-opens="react"
            ref={voidEvents('void-button', { 'void-click': () => show('react') })}
          >
            <TablerIcon name="mood-plus" size={24} />
          </void-button>
        </div>
        <void-divider />
      </Show>
      <div class="sf-msg-drawer__actions">
        <Show when={props.onInsertReference && props.channel}>
          {action('arrow-back-up', () => 'Reply', () => reply(replyTo()))}
          <Show when={repliesGoElsewhere(replyTo(), msg().from)}>
            {action('arrow-back-up', () => `Reply to @${msg().from} only`, () => reply())}
          </Show>
        </Show>
        <Show when={msg().body.trim() !== ''}>
          {action('copy', () => (copied() === 'text' ? 'Copied' : 'Copy text'), () => copy('text', msg().body))}
        </Show>
        <Show when={props.channel}>
          {action(
            'link',
            () => (copied() === 'link' ? 'Copied' : 'Copy link'),
            () => copy('link', buildMessagePermalink(props.channel!, messageRef())),
          )}
        </Show>
        <Show when={props.channel || msg().body.trim() !== ''}>
          <void-divider />
        </Show>
        <Show when={props.onShowReferences && msg().seq && msg().id != null}>
          {action(
            'messages',
            () => 'References',
            () => {
              const id = msg().id!;
              closeThen(() => props.onShowReferences?.(id));
            },
            'elsewhere',
          )}
        </Show>
        <Show when={props.onViewInChannel && props.channel}>
          {action(
            'arrow-up-right',
            () => 'View in channel',
            () => {
              const target = {
                channel: props.channel!,
                seq: messageRef().seq,
                messageId: messageRef().seq ? undefined : msg().id,
              };
              closeThen(() => props.onViewInChannel?.(target));
            },
            'elsewhere',
          )}
        </Show>
        <Show when={props.onRemovePreviews && msg().id != null && msg().from === props.currentUsername && hasLinkPreviews(msg())}>
          {action('trash', () => 'Remove preview', () => {
            props.onRemovePreviews?.(msg().id!);
            props.onClose();
          })}
        </Show>
        {action('info-circle', () => 'Message info', () => show('info'), 'info')}
      </div>
    </>
  );

  const title = () => {
    if (view() === 'react') return 'Add a reaction';
    if (view() === 'info') return 'Message info';
    return props.message ? `Message from ${props.message.from}` : 'Message';
  };

  const drawerEvents = voidEvents('void-drawer', {
    'void-close': (e) => {
      if (e.target === e.currentTarget) props.onClose();
    },
  });

  return (
    <void-drawer
      class={`sf-msg-drawer sf-msg-drawer--${view()}`}
      side="bottom"
      open={props.open || undefined}
      ref={(el) => {
        drawerEl = el;
        drawerEvents(el);
      }}
    >
      <void-drawer-title>{title()}</void-drawer-title>
      <Show when={view() !== 'panel'}>
        <void-button
          class="sf-msg-drawer__back"
          variant="ghost"
          aria-label="Back"
          ref={voidEvents('void-button', { 'void-click': () => show('panel') })}
        >
          <TablerIcon name="chevron-left" size={24} />
        </void-button>
      </Show>
      <void-drawer-body>
        <Show when={props.message}>
          {(msg) => (
            <>
              <Show when={view() === 'panel'}>{panel(msg)}</Show>
              <Show when={view() === 'react'}>
                <EmojiPicker
                  class="sf-msg-drawer__picker"
                  size="lg"
                  customMedia={props.customMedia}
                  onSelect={(picked) => react(pickedSelector(picked))}
                />
              </Show>
              <Show when={view() === 'info'}>
                <MessageInfoDetails channel={props.channel ?? ''} message={msg()} sender={props.sender} currentUsername={props.currentUsername} />
              </Show>
            </>
          )}
        </Show>
      </void-drawer-body>
    </void-drawer>
  );
}
