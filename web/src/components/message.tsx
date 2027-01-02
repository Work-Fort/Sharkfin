// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onSettled, untrack, type Accessor } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type {
  Attachment,
  CustomEmojiSpan,
  CustomMediaRef,
  Handle,
  LinkPreview,
  MessageMetadata,
  PromptResponse,
  ChecklistItemState,
  ReactionGroup,
  ReactionSelector,
  ServiceCard,
  User,
  UserMetadata,
} from '@workfort/sharkfin-client';
import '../styles/markdown.css';
import {
  formatFullTimestamp,
  formatLocalizedTimestamp,
  formatTime,
  formatTimestampTooltip,
} from '../lib/date';
import { buildMessagePermalink, formatReplyReference, parseReplyTo, repliesGoElsewhere, type DeepLinkTarget } from '../lib/deeplink';
import { BROADCAST_MENTIONS, bodyMentionsUser, parseMessageSegments, sameSegments } from '../lib/mentions';
import { splitTimestamps } from '../lib/timestamps';
import { isBotType } from '../lib/identity-type';
import { QUICK_REACTIONS, groupSelector } from '../lib/reactions';
import { domEvent, voidEvents } from '../lib/void-events';
import { LazyTooltip } from './lazy-tooltip';
import { focusEmojiSearch } from '../lib/emoji-search';
import { markEmojis, sameEmojiSpans, splitEmojis, unmarkEmojis } from '../lib/custom-media';
import type { CustomMediaStore } from '../stores/custom-media';
import { CustomEmoji, Sticker } from './custom-emoji';
import { EmojiPicker, pickedSelector } from './custom-picker';
import { MessageAttachments, type RefreshLink } from './attachments';
import type { AttachmentShares } from '../stores/attachment-shares';
import type { LiveDesignStore } from '../stores/live-designs';
import { announcedDesign } from '../lib/live-design';
import { LinkPreviews } from './link-previews';
import { hasLinkPreviews } from '../lib/link-previews';
import { LiveDesignCard } from './live-design-card';
import { QuestionCard } from './question-card';
import { SenderAvatar, senderName } from './sender-avatar';
import { StatusEmoji } from './status-emoji';
import { AgentCard } from './agent-card';
import { ServiceCardView } from './service-card';
import { cardPings } from '../lib/service-card';
import { cardActionMark, cardClosed, cardFor, cardMarkLabel, cardReaders, cardUpdatedAt, stripCardRef } from '../lib/card-action';
import { CardRevision } from './card-revision';
import { agentCardMediaIds, parseAgentCard } from '../lib/agent-card';
import { CommandCard, CommandCardTile } from './command-card';
import { commandTitle, parseCommandCard, resultFromCard } from '../lib/commands';
import { parseQuestion, questionMediaIds, type AnswerInput, type AnswerOutcome } from '../lib/question';
import { IdentityBadge } from './identity-badge';
import { MarkdownContent } from './markdown-content';
import { renderEntityCode, renderEntityText } from './entity-pill';
import { MENTION_CLASS } from './shared-profile';
import { MentionHoverCard, UserHoverCard } from './user-card';
import type { HoldStore } from '../stores/holds';

/** Unique per rendered message without an id, so its media gallery group stays its own. */
let nextFallbackId = 0;

const ALERT_LINE_RE = /^\[(FIRING|RESOLVED)(?::(\d+))?\]\s+([^\n]+)(?:\n([\s\S]*))?$/i;

function formatReactorTooltip(users: string[]): string {
  if (users.length === 0) return '';
  if (users.length === 1) return users[0];
  if (users.length === 2) return `${users[0]} and ${users[1]}`;
  if (users.length <= 5) {
    return `${users.slice(0, -1).join(', ')}, and ${users[users.length - 1]}`;
  }
  return `${users.slice(0, 4).join(', ')} +${users.length - 4} more`;
}

interface ParsedAlert {
  status: 'FIRING' | 'RESOLVED';
  badge: string;
  title: string;
  details: string;
}

function parseAlertBody(body: string): ParsedAlert | null {
  const match = body.match(ALERT_LINE_RE);
  if (!match) return null;
  const status = match[1].toUpperCase() as 'FIRING' | 'RESOLVED';
  const count = match[2];
  return {
    status,
    badge: count ? `${status}:${count}` : status,
    title: match[3].trim(),
    details: (match[4] ?? '').trim(),
  };
}

/** A timestamp written in a message, shown in the viewer's timezone. */
function InlineTimestamp(props: { value: string; ready: boolean }) {
  return (
    <LazyTooltip ready={props.ready} text={formatTimestampTooltip(props.value)} class="sf-timestamp-tooltip">
      <time class="sf-timestamp" datetime={props.value} tabindex={0}>
        {formatLocalizedTimestamp(props.value)}
      </time>
    </LazyTooltip>
  );
}

interface MessageProps {
  channel?: string;
  messageId?: number;
  /** Per-channel message seq; used for references and permalinks (falls back to messageId). */
  messageSeq?: number;
  highlighted?: boolean;
  /** Mount the action bar, tooltips and cards now: the keyboard may reach this message next. */
  primed?: boolean;
  from: string;
  fromType?: string;
  /** The sender's live record (presence and current metadata). */
  sender?: User;
  /** The sender's metadata as recorded on this message. */
  senderMetadata?: UserMetadata;
  /** Holds and releases the sender from its card; missing hides the controls. */
  agentControl?: HoldStore;
  body: string;
  /** Custom emojis in `body`, and the assets they name. */
  customEmojiSpans?: CustomEmojiSpan[];
  customEmojis?: CustomMediaRef[];
  /** The message is this sticker; `body` is its name. */
  sticker?: CustomMediaRef;
  attachments?: Attachment[];
  refreshLink?: RefreshLink;
  shares?: AttachmentShares;
  liveDesigns?: LiveDesignStore;
  sentAt: string;
  continuation?: boolean;
  mentions?: string[];
  /** Mentioned names that can't read the channel; set only for the sender. */
  unreadableMentions?: string[];
  isDM?: boolean;
  /** The sender supplied `mentions`; mention-like body text does not count. */
  mentionsExplicit?: boolean;
  reactions?: ReactionGroup[];
  canReact?: boolean;
  onToggleReaction?: (messageId: number, emoji: ReactionSelector) => void;
  /** The custom emojis to react with. */
  customMedia?: CustomMediaStore;
  /** The message's emoji picker or Reply menu opened or closed (also when the row goes away while open). */
  onOverlayOpenChange?: (open: boolean, row: HTMLElement) => void;
  /** Opens the right-side Message Info drawer for this message. */
  onShowInfo?: (messageId: number) => void;
  /** Lists the later messages that link to this one. */
  onShowReferences?: (messageId: number) => void;
  /** True while this message is shown in the Message Info drawer. */
  infoActive?: boolean;
  currentUsername?: string;
  knownUsers?: ReadonlySet<string>;
  /** Live user records, for the cards of mentioned users. */
  usersByName?: ReadonlyMap<string, User>;
  handlesBySlug?: ReadonlyMap<string, Handle>;
  knownChannels?: ReadonlySet<string>;
  /** Former channel names (lowercase) -> live name, for links to renamed channels. */
  channelAliases?: ReadonlyMap<string, string>;
  onSelectChannel?: (channel: string) => void;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  onInsertReference?: (ref: string) => void;
  /** Latest feed: show a clickable source-channel tag in the header. */
  showChannelTag?: boolean;
  /** What people see as the channel's name, for that tag. Default: the name. */
  channelLabel?: string;
  /** Message metadata; `a2ui` + `a2ui_prompt` make it a question card. */
  metadata?: MessageMetadata;
  /** Drawn in place of the body, which says the same in plain text. */
  serviceCard?: ServiceCard;
  /** Cards of the links in the body; see Message in the client. */
  linkPreviews?: LinkPreview[];
  linkPreviewsPending?: boolean;
  linkPreviewsRemoved?: boolean;
  /** Removes the cards for everyone. Offered only on the viewer's own message. */
  onRemovePreviews?: (messageId: number) => void;
  /** Answers to this question (history or the a2ui.responded push). */
  promptResponses?: PromptResponse[];
  /** The viewer's identity type, to decide who may answer. */
  currentUserType?: string;
  onAnswer?: (messageId: number, answer: AnswerInput) => Promise<AnswerOutcome>;
  /** Per-item state of a checklist card (history or the a2ui.checklist_updated push). */
  checklistState?: ChecklistItemState[];
  onToggleChecklist?: (messageId: number, itemId: string, checked: boolean) => Promise<unknown>;
}

function formatUnreadableMentions(names: string[], where: string): string {
  const people = names.map((n) => `@${n}`);
  const list = people.length > 1 ? `${people.slice(0, -1).join(', ')} and ${people.at(-1)}` : people[0];
  return `${list} can't read ${where} and ${people.length > 1 ? "weren't" : "wasn't"} notified.`;
}

export function Message(props: MessageProps) {
  const channelTagLabel = () => `#${props.channelLabel ?? props.channel ?? ''}${props.messageSeq ? `#${props.messageSeq}` : ''}`;
  let msgEl!: HTMLDivElement;
  const [copiedAction, setCopiedAction] = createSignal<'text' | 'link' | null>(null);
  const [actionPickerOpen, setActionPickerOpen] = createSignal(false);
  const [replyMenuOpen, setReplyMenuOpen] = createSignal(false);
  const [barPickerOpen, setBarPickerOpen] = createSignal(false);

  const overlayOpen = createMemo(() => actionPickerOpen() || replyMenuOpen() || barPickerOpen());
  createEffect(
    () => overlayOpen(),
    (open) => {
      const notify = props.onOverlayOpenChange;
      if (!open || !notify) return;
      notify(true, msgEl);
      return () => notify(false, msgEl);
    },
  );

  // The action bar, tooltips and hover cards are most of a message's elements, and only the message in use shows them:
  // they are mounted when the pointer or focus first gets here, and stay.
  const [reached, setReached] = createSignal(false);
  const interactive = createMemo<boolean>((was) => Boolean(was || reached() || props.primed));
  function reach() {
    if (untrack(interactive)) return;
    const focused = document.activeElement;
    setReached(true);
    if (!(focused instanceof HTMLElement) || !msgEl.contains(focused)) return;
    // Its tooltip or card is put around the focused element, which moves it and so takes its focus. After the update.
    queueMicrotask(() => {
      if (document.activeElement !== focused && focused.isConnected) focused.focus({ preventScroll: true });
    });
  }
  const onEnter = domEvent('pointerenter', reach);
  const onFocusIn = domEvent('focusin', reach);

  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  const messageRef = () => ({ seq: props.messageSeq, id: props.messageId });
  /** Latest feed: opens the message in its own channel, scrolled to it and highlighted (the deep-link path). */
  const openInChannel = () =>
    props.onNavigateDeepLink?.({
      channel: props.channel,
      seq: props.messageSeq,
      messageId: props.messageSeq ? undefined : props.messageId,
    });
  const fallbackKey = `msg-${++nextFallbackId}`;

  onSettled(() => () => {
    clearTimeout(copiedTimer);
  });

  function copyWithFeedback(kind: 'text' | 'link', value: string) {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(value).catch(() => {});
    }
    clearTimeout(copiedTimer);
    setCopiedAction(kind);
    copiedTimer = setTimeout(() => {
      setCopiedAction((cur) => (cur === kind ? null : cur));
    }, 1500);
  }

  // By value: a reaction or a reload replaces the message row, and the same spans must not redraw the text
  // (which would close an open mention card).
  const emojiSpans = createMemo(() => props.customEmojiSpans ?? [], { equals: sameEmojiSpans });
  const hasCustomEmojis = createMemo(() => emojiSpans().length > 0);
  const emojiById = createMemo(() => new Map((props.customEmojis ?? []).map((r) => [r.id, r])));
  /** Text of the body, with a picture for each mark that markEmojis() left. */
  const renderBodyText = (text: string, ctx?: { inLink?: boolean }): JSX.Element => (
    <For each={splitEmojis(text)}>
      {(part) => {
        if (typeof part === 'string') return renderRichText(part, ctx);
        const span = () => emojiSpans()[part];
        return <CustomEmoji picture={emojiById().get(span()?.assetId ?? '')} fallbackName={span()?.fallbackName} />;
      }}
    </For>
  );
  const literal = (text: string) => unmarkEmojis(text, emojiSpans());
  const renderText = () => (
    <Show when={hasText()}>
      <Show
        when={props.sticker}
        fallback={
          <div class="sf-msg__text">
            <MarkdownContent
              // Spans count from the start of the body, so they are marked before anything is taken off.
              content={cardMark() ? stripCardRef(marked()) : marked()}
              literal={hasCustomEmojis() ? literal : undefined}
              renderText={hasCustomEmojis() ? renderBodyText : renderRichText}
              renderCode={renderEntityCode}
              onNavigateDeepLink={props.onNavigateDeepLink}
            />
          </div>
        }
      >
        {(sticker) => <Sticker picture={sticker()} fallbackName={props.body.replace(/^:|:$/g, '')} />}
      </Show>
    </Show>
  );
  /** The message's own words, unless they only repeat the title, and the card. */
  const renderDesign = () => (
    <>
      <Show when={design() && props.body.trim() !== design()!.title.trim()}>{renderText()}</Show>
      <LiveDesignCard
        id={designId()!}
        designs={props.liveDesigns!}
        attachments={props.attachments}
        onSelectChannel={props.onSelectChannel}
        fallback={renderText()}
      />
    </>
  );
  const viewerSender = () => ({ name: props.from, type: props.fromType, user: props.sender, sentAt: props.sentAt });
  const marked = createMemo(() => markEmojis(props.body, emojiSpans()));
  const serviceCard = createMemo(() => props.serviceCard);
  const question = createMemo(() => (serviceCard() ? null : parseQuestion(props.metadata)));
  const commandCard = createMemo(() => parseCommandCard(props.metadata));
  /** The command card this message is drawn as: the app's tile and the card's own header replace the sender's. */
  const appCard = () => (serviceCard() || alert() || question() ? null : commandCard());
  const replyTo = createMemo(() => parseReplyTo(props.metadata));
  // Offer a sender-only reply when reply_to routes elsewhere.
  const replyToOthers = createMemo(() => repliesGoElsewhere(replyTo(), props.from));
  const agentCard = createMemo(() => parseAgentCard(props.metadata));
  const designId = createMemo(() => (props.liveDesigns ? announcedDesign(props.metadata) : null));
  /** Its card shows the design, and its pane the files: every revision is one more attachment. */
  const design = () => (designId() ? props.liveDesigns?.get(designId()!) : undefined);
  const cardMark = createMemo(() => cardActionMark(props.metadata));
  /** The revision of the card this reply refers to, opened under the reply. */
  const [revisionOpen, setRevisionOpen] = createSignal(false);
  // A card that can't be shown falls back to its text, so its files are listed as ordinary attachments.
  const [agentCardFailed, setAgentCardFailed] = createSignal(false);
  const questionMedia = createMemo(
    () => new Set([...questionMediaIds(question(), props.attachments), ...(agentCardFailed() ? [] : agentCardMediaIds(agentCard()))]),
  );
  /** Files outside the question's card, which shows every picture of its message. */
  const listedFiles = createMemo(() => (design() ? [] : (props.attachments ?? [])).filter((a) => !questionMedia().has(a.id)));
  const hasFiles = () => listedFiles().length > 0;
  const hasText = () => props.body.trim() !== '' || !hasFiles();
  const alert = createMemo(() => (serviceCard() ? null : parseAlertBody(props.body)));
  const canRemovePreviews = () =>
    Boolean(props.onRemovePreviews && props.messageId != null && props.currentUsername && props.from === props.currentUsername && hasLinkPreviews(props));
  const canInteractReactions = () => Boolean(props.canReact && props.messageId != null && props.onToggleReaction);

  const renderTimestamp = (extraClass?: string) => {
    const shortTime = () => formatTime(props.sentAt);
    const fullTime = () => formatFullTimestamp(props.sentAt);
    const timeEl = () => (
      <time
        class={extraClass ? `sf-msg__time ${extraClass}` : 'sf-msg__time'}
        datetime={props.sentAt}
        tabindex={0}
      >
        {shortTime()}
      </time>
    );
    return (
      <LazyTooltip ready={interactive()} text={fullTime()} class="sf-msg__time-tooltip">
        {timeEl()}
      </LazyTooltip>
    );
  };

  const renderChannelTag = () => (
    <Show when={props.showChannelTag && props.channel}>
      <Show
        when={props.onNavigateDeepLink}
        fallback={<span class="sf-channel-ref sf-msg__channel-tag">{channelTagLabel()}</span>}
      >
        <button
          type="button"
          class="sf-channel-ref sf-channel-ref--link sf-msg__channel-tag"
          title={`Open in #${props.channel}`}
          onClick={openInChannel}
        >
          {channelTagLabel()}
        </button>
      </Show>
    </Show>
  );

  const renderReactionPicker = (
    isOpen: Accessor<boolean>,
    setOpen: (open: boolean) => void,
    align: 'start' | 'end',
    trigger: JSX.Element,
  ) => (
    <Show when={interactive()} fallback={trigger}>
      <void-popover
        class="sf-msg__react-popover"
        side="top"
        align={align}
        close-on-select
        ref={voidEvents('void-popover', {
          'void-open': (e) => {
            setOpen(true);
            focusEmojiSearch(e.currentTarget as HTMLElement);
          },
          'void-close': () => setOpen(false),
        })}
      >
        <void-popover-trigger>{trigger}</void-popover-trigger>
        <void-popover-content>
          <Show when={isOpen()}>
            <EmojiPicker
              size="sm"
              quick={QUICK_REACTIONS}
              customMedia={props.customMedia}
              onSelect={(picked) => {
                if (props.messageId != null) props.onToggleReaction?.(props.messageId, pickedSelector(picked));
              }}
            />
          </Show>
        </void-popover-content>
      </void-popover>
    </Show>
  );
  const isSelfMentioned = createMemo(() => {
    const me = props.currentUsername;
    if (!me || props.from === me) return false;
    if (props.mentions?.includes(me)) return true;
    if (props.mentionsExplicit) return false;
    return bodyMentionsUser(props.body, me);
  });

  /** Who the message calls without naming them in its service card. By value, so that no open mention card closes. */
  const pings = createMemo(
    () => {
      const card = serviceCard();
      return card ? cardPings(props.mentions, card.markdown, props.body, props.handlesBySlug) : [];
    },
    { equals: (a, b) => a.join() === b.join() },
  );

  /** `card`: text of a service card, which calls nobody. Only the message's mentions do. */
  const renderRichText = (text: string, ctx?: { inLink?: boolean; card?: boolean }): JSX.Element => {
    // knownUsers is a new set on every presence event. Keep the rendered segments
    // when they come out the same, or an open mention card would be torn down.
    const segments = createMemo(
      () => parseMessageSegments(text, props.knownUsers, props.knownChannels, props.channelAliases),
      { equals: sameSegments },
    );
    return (
      <For each={segments()}>
        {(seg) => {
          if (seg.type === 'mention') {
            if (ctx?.card && BROADCAST_MENTIONS.has(seg.value.toLowerCase())) return <>@{seg.value}</>;
            // Reactive: in Scope the username and handles resolve after the
            // first render, and handle holders change live (handle.changed).
            const handle = () => props.handlesBySlug?.get(seg.value);
            const isSelf = () => {
              const me = props.currentUsername;
              const self = props.currentUsername === seg.value || Boolean(me && handle()?.holder === me);
              if (props.mentionsExplicit || ctx?.card) {
                // Live messages list the handle itself; history lists its holder.
                return self && Boolean(props.mentions?.some((m) => m === seg.value || m === me));
              }
              return self || seg.value.toLowerCase() === 'all';
            };
            const isUser = () => Boolean(props.usersByName?.has(seg.value));
            const hasCard = () =>
              !BROADCAST_MENTIONS.has(seg.value.toLowerCase()) && (isUser() || Boolean(handle()));
            const pill = (card?: { describedBy: () => string | undefined }) => (
              <span
                class={MENTION_CLASS}
                data-self={isSelf() ? '' : undefined}
                tabindex={card ? 0 : undefined}
                aria-describedby={card?.describedBy()}
              >
                @{seg.value}
              </span>
            );
            return (
              <Show when={hasCard()} fallback={pill()}>
                <MentionHoverCard
                  ready={interactive()}
                  name={seg.value}
                  // A username wins over a handle of the same name, as on the server.
                  handle={isUser() ? undefined : handle()}
                  usersByName={props.usersByName}
                  trigger={(describedBy) => pill({ describedBy })}
                />
              </Show>
            );
          }
          if (seg.type === 'channel') {
            return (
              <Show
                when={seg.navigable && props.onSelectChannel}
                fallback={<span class="sf-channel-ref">#{seg.value}</span>}
              >
                <button
                  type="button"
                  class="sf-channel-ref sf-channel-ref--link"
                  title={seg.canonical ? `Renamed to #${seg.canonical}` : undefined}
                  onClick={() => props.onSelectChannel?.(seg.canonical ?? seg.value)}
                >
                  #{seg.value}
                </button>
              </Show>
            );
          }
          if (seg.type === 'message-ref') {
            return (
              <Show
                when={seg.navigable && props.onNavigateDeepLink}
                fallback={<span class="sf-channel-ref">{seg.label}</span>}
              >
                <button
                  type="button"
                  class="sf-channel-ref sf-channel-ref--link"
                  title={seg.canonical ? `Renamed to #${seg.canonical}` : undefined}
                  onClick={() => props.onNavigateDeepLink?.({ channel: seg.canonical ?? seg.channel, seq: seg.seq })}
                >
                  {seg.label}
                </button>
              </Show>
            );
          }
          return (
            <For each={splitTimestamps(seg.value)}>
              {(part) =>
                part.type === 'timestamp' ? (
                  <InlineTimestamp value={part.value} ready={interactive()} />
                ) : ctx?.inLink ? (
                  <>{part.value}</>
                ) : (
                  renderEntityText(part.value)
                )
              }
            </For>
          );
        }}
      </For>
    );
  };

  const renderCardText = (text: string, ctx?: { inLink?: boolean }) => renderRichText(text, { ...ctx, card: true });
  const renderServiceCard = (card: Accessor<ServiceCard>) => (
    <>
      <Show when={pings().length > 0}>
        <div class="sf-service-pings">
          <For each={pings()}>{(name) => <span>{renderCardText(`@${name}`)}</span>}</For>
        </div>
      </Show>
      <ServiceCardView
        card={card()}
        renderText={renderCardText}
        renderCode={renderEntityCode}
        onNavigateDeepLink={props.onNavigateDeepLink}
      />
    </>
  );

  return (
    <div
      ref={(el) => {
        msgEl = el;
        onEnter(el);
        onFocusIn(el);
      }}
      class={`sf-msg${props.continuation ? ' sf-msg--cont' : ''}${
        props.highlighted ? ' sf-msg--highlighted' : ''
      }${props.infoActive ? ' sf-msg--info-active' : ''}${
        isSelfMentioned() ? ' sf-msg--mentioned' : isBotType(props.fromType) && !serviceCard() ? ' sf-msg--bot' : ''
      }${serviceCard() ? ` sf-msg--service-${serviceCard()!.layout}` : ''}${
        actionPickerOpen() || replyMenuOpen() ? ' sf-msg--picker-open' : ''
      }`}
      data-message-id={props.messageId}
      data-message-seq={props.messageSeq}
    >
      <div class="sf-msg__gutter">
        <Show
          when={!appCard()}
          fallback={
            <CommandCardTile
              snapshot
              icon={appCard()?.serviceIcon}
              name={appCard()?.serviceLabel || commandTitle(appCard()?.command ?? '')}
            />
          }
        >
          <Show
            when={props.continuation}
            fallback={
              <UserHoverCard
                ready={interactive()}
                username={props.from}
                type={props.fromType}
                user={props.sender}
                recordedMetadata={props.senderMetadata}
                agentControl={props.agentControl}
                messageId={props.messageId}
                trigger={(describedBy) => (
                  <SenderAvatar
                    class="sf-msg__avatar"
                    username={props.from}
                    type={props.fromType}
                    user={props.sender}
                    size="md"
                    tabindex={0}
                    aria-describedby={describedBy()}
                  />
                )}
              />
            }
          >
            {renderTimestamp('sf-msg__time--gutter')}
          </Show>
        </Show>
      </div>
      <div class="sf-msg__body">
        <Show when={!props.continuation && !appCard()}>
          <div class="sf-msg__header">
            {/* Hover only: the avatar beside it is the keyboard stop. */}
            <UserHoverCard
              ready={interactive()}
              username={props.from}
              type={props.fromType}
              user={props.sender}
              recordedMetadata={props.senderMetadata}
              agentControl={props.agentControl}
              messageId={props.messageId}
              trigger={() => <span class="sf-msg__author">{senderName(props.from, props.fromType, props.sender)}</span>}
            />
            <StatusEmoji status={props.sender?.status} ready={interactive()} />
            <IdentityBadge type={props.fromType} />
            {renderChannelTag()}
            {renderTimestamp()}
          </div>
        </Show>
        <Show when={cardMark()}>
          {(m) => (
            <div
              class="sf-card-mark"
              data-testid="card-action-mark"
              data-text={m().text}
              title={
                m().text === 'fixed'
                  ? `This text was written by the card's agent (card #${props.channel ?? ''}#${m().seq}, revision ${m().revision}). It was not typed by ${props.from}.`
                  : `This text comes from the card's data (card #${props.channel ?? ''}#${m().seq}, revision ${m().revision}), where ${props.from} may have typed it.`
              }
            >
              From a card ·{' '}
              <Show when={props.onNavigateDeepLink && props.channel} fallback={<span>#{props.channel}#{m().seq}</span>}>
                <button
                  type="button"
                  class="sf-card-mark__ref"
                  data-testid="card-action-mark-ref"
                  onClick={() => props.onNavigateDeepLink?.({ channel: props.channel, seq: m().seq })}
                >
                  #{props.channel}#{m().seq}
                </button>
              </Show>{' '}
              · {cardMarkLabel(m().text, props.from)}
              <Show when={props.channel && m().seq}>
                {' · '}
                <button
                  type="button"
                  class="sf-card-mark__ref"
                  data-testid="card-action-mark-revision"
                  aria-expanded={revisionOpen() ? 'true' : 'false'}
                  onClick={() => setRevisionOpen((v) => !v)}
                >
                  revision {m().revision}
                </button>
              </Show>
            </div>
          )}
        </Show>
        <Show when={cardMark() && revisionOpen() && props.channel}>
          <CardRevision
            channel={props.channel!}
            seq={cardMark()!.seq}
            revision={cardMark()!.revision}
            person={props.from}
            onClose={() => setRevisionOpen(false)}
            refreshLink={props.refreshLink}
            renderText={renderRichText}
            renderCode={renderEntityCode}
            onNavigateDeepLink={props.onNavigateDeepLink}
          />
        </Show>
        <Show when={serviceCard()}>{renderServiceCard}</Show>
        <Show
          when={alert()}
          fallback={serviceCard() ? undefined :
            <Show when={question()} fallback={
              <Show when={commandCard()} fallback={
                <Show when={agentCard()} fallback={designId() ? renderDesign() : renderText()}>
                  {(card) => (
                    <AgentCard
                      card={card()}
                      attachments={props.attachments}
                      refreshLink={props.refreshLink}
                      group={`message-${props.messageId ?? fallbackKey}`}
                      sender={viewerSender()}
                      channel={props.channel}
                      seq={props.messageSeq ?? props.messageId}
                      senderName={props.from}
                      readers={cardReaders(props.metadata)}
                      forUsers={cardFor(props.metadata)}
                      currentUsername={props.currentUsername}
                      updatedAt={cardUpdatedAt(props.metadata)}
                      closed={cardClosed(props.metadata)}
                      renderText={renderRichText}
                      renderCode={renderEntityCode}
                      onNavigateDeepLink={props.onNavigateDeepLink}
                      fallback={renderText()}
                      onFailedChange={setAgentCardFailed}
                    />
                  )}
                </Show>
              }>
                {(card) => (
                  <CommandCard
                    command={card().command}
                    result={resultFromCard(card())}
                    serviceLabel={card().serviceLabel}
                    snapshot
                    snapshotAt={card().fetched_at ?? props.sentAt}
                    sharedBy={
                      <UserHoverCard
                        ready={interactive()}
                        username={props.from}
                        type={props.fromType}
                        user={props.sender}
                        recordedMetadata={props.senderMetadata}
                        agentControl={props.agentControl}
                        messageId={props.messageId}
                        trigger={(describedBy) => (
                          <span class="sf-command-card__sharer" tabindex={0} aria-describedby={describedBy()}>
                            {props.sender?.displayName || props.from}
                          </span>
                        )}
                      />
                    }
                    headerEnd={renderChannelTag()}
                    renderText={renderRichText}
                    renderCode={renderEntityCode}
                    onNavigateDeepLink={props.onNavigateDeepLink}
                  />
                )}
              </Show>
            }>
              {(q) => (
                <QuestionCard
                  messageId={props.messageId}
                  prompt={q()}
                  responses={props.promptResponses}
                  checklistState={props.checklistState}
                  onToggleChecklist={props.onToggleChecklist}
                  currentUsername={props.currentUsername}
                  currentUserType={props.currentUserType}
                  attachments={props.attachments}
                  refreshLink={props.refreshLink}
                  group={`message-${props.messageId ?? fallbackKey}`}
                  sender={viewerSender()}
                  onAnswer={props.onAnswer}
                  renderText={renderRichText}
                  renderCode={renderEntityCode}
                  onNavigateDeepLink={props.onNavigateDeepLink}
                  displayNameOf={(u) => props.usersByName?.get(u)?.displayName}
                  fallback={renderText()}
                />
              )}
            </Show>
          }
        >
          {(parsed) => (
            <div class={`sf-msg__alert sf-msg__alert--${parsed().status.toLowerCase()}`}>
              <div class="sf-msg__alert-head">
                <void-badge
                  size="sm"
                  variant="filled"
                  color={parsed().status === 'FIRING' ? 'error' : 'success'}
                >
                  {parsed().badge}
                </void-badge>
                <span class="sf-msg__alert-title">{parsed().title}</span>
              </div>
              <Show when={parsed().details}>
                <void-prose compact width="full" preserve class="sf-msg__text sf-msg__alert-details">
                  {parsed().details}
                </void-prose>
              </Show>
            </div>
          )}
        </Show>
        <Show when={hasFiles()}>
          <MessageAttachments
            attachments={listedFiles()}
            group={`message-${props.messageId ?? fallbackKey}`}
            refreshLink={props.refreshLink}
            shares={props.shares}
            sender={viewerSender()}
            caption={alert() ? undefined : props.body}
            renderText={renderRichText}
            renderCode={renderEntityCode}
            onNavigateDeepLink={props.onNavigateDeepLink}
          />
        </Show>
        <LinkPreviews previews={props.linkPreviews} pending={props.linkPreviewsPending} removed={props.linkPreviewsRemoved} />
        <Show when={props.unreadableMentions?.length ? props.unreadableMentions : undefined}>
          {(names) => (
            <div class="sf-msg__unreadable" role="status">
              {formatUnreadableMentions(names(), props.isDM ? 'this conversation' : `#${props.channel ?? ''}`)}
            </div>
          )}
        </Show>
        <Show when={(props.reactions?.length ?? 0) > 0}>
          <void-reaction-bar class="sf-msg__reactions">
            <For each={props.reactions ?? []}>
              {(group) => {
                const isPressed = () => Boolean(props.currentUsername && group.users.includes(props.currentUsername));
                const tooltipText = () => formatReactorTooltip(group.users);
                const selector = groupSelector(group);
                // A retired emoji can only be taken back, and a hidden one has no ID to name it by.
                const canToggle = () =>
                  canInteractReactions() && selector !== undefined && (!group.customEmoji?.retired || isPressed());
                const pill = () => (
                  <void-reaction
                    size="sm"
                    value={group.customEmojiId ?? group.emoji}
                    count={group.count}
                    pressed={isPressed() || undefined}
                    disabled={!canToggle() || undefined}
                    label={tooltipText() ? `${group.emoji} reacted by ${tooltipText()}` : group.emoji}
                    ref={voidEvents('void-reaction', {
                      'void-change': (e) => {
                        e.preventDefault();
                        if (canToggle() && props.messageId != null) {
                          props.onToggleReaction?.(props.messageId, selector!);
                        }
                      },
                    })}
                  >
                    <Show when={group.customEmoji} fallback={group.emoji}>
                      {(ref) => <CustomEmoji picture={ref()} fallbackName={group.emoji.replace(/^:|:$/g, '')} />}
                    </Show>
                  </void-reaction>
                );
                return (
                  <LazyTooltip ready={interactive()} text={tooltipText()}>
                    {pill()}
                  </LazyTooltip>
                );
              }}
            </For>
            <Show when={canInteractReactions()}>
              {renderReactionPicker(
                barPickerOpen,
                setBarPickerOpen,
                'start',
                <button type="button" class="sf-msg__react-add" aria-label="Add reaction" title="Add reaction">
                  {/* Tabler "mood-plus" */}
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M20.985 12.528a9 9 0 1 0 -8.45 8.456" />
                    <path d="M16 19h6" />
                    <path d="M19 16v6" />
                    <path d="M9 10h.01" />
                    <path d="M15 10h.01" />
                    <path d="M9.5 15c.658 .64 1.56 1 2.5 1s1.842 -.36 2.5 -1" />
                  </svg>
                </button>,
              )}
            </Show>
          </void-reaction-bar>
        </Show>
      </div>
      <div class="sf-msg__actions-col">
        <Show when={interactive()}>
          <div class="sf-msg__actions" role="toolbar" aria-label="Message actions">
            <Show when={canInteractReactions()}>
              {renderReactionPicker(
                actionPickerOpen,
                setActionPickerOpen,
                'end',
                <void-button size="sm" variant="ghost" aria-label="Add reaction" title="Add reaction">
                  <svg class="sf-msg__react-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <circle cx="8" cy="8" r="6.25" />
                    <circle cx="5.8" cy="6.6" r="0.65" fill="currentColor" stroke="none" />
                    <circle cx="10.2" cy="6.6" r="0.65" fill="currentColor" stroke="none" />
                    <path d="M5.4 9.7c.65 1 1.55 1.55 2.6 1.55s1.95-.55 2.6-1.55" />
                  </svg>
                </void-button>,
              )}
            </Show>
            <Show when={hasText()}>
              <void-button
                size="sm"
                variant="ghost"
                aria-label="Copy message text"
                ref={voidEvents('void-button', { 'void-click': () => copyWithFeedback('text', props.body) })}
              >
                {copiedAction() === 'text' ? 'Copied' : 'Copy'}
              </void-button>
            </Show>
            <Show when={props.channel && props.messageId != null}>
              <void-popover
                class="sf-msg__reply-popover"
                side="bottom"
                align="end"
                close-on-select
                ref={voidEvents('void-popover', {
                  'void-open': () => setReplyMenuOpen(true),
                  'void-close': () => setReplyMenuOpen(false),
                })}
              >
                <void-popover-trigger>
                  <void-button
                    size="sm"
                    variant="ghost"
                    aria-label="Reply options"
                  >
                    <Show when={copiedAction() !== 'link'} fallback="Copied">
                      {/* In an element: older Voidable themes take a labelled button whose only child element is an svg for
                          an icon button, whatever text is beside it, and drop its padding. */}
                      <span>Reply</span>
                      <svg class="sf-msg__chevron" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <path d="M4.5 6.25 8 9.75l3.5-3.5" />
                      </svg>
                    </Show>
                  </void-button>
                </void-popover-trigger>
                <void-popover-content>
                  <Show when={replyMenuOpen()}>
                    <void-menu
                      class="sf-msg__reply-menu"
                      open
                      size="sm"
                      aria-label="Reply options"
                      ref={voidEvents('void-menu', {
                        'void-select': (e) => {
                          const action = e.detail?.value;
                          if (action === 'insert' && props.onInsertReference) {
                            props.onInsertReference(formatReplyReference(props.from, props.channel!, messageRef(), replyTo()));
                          } else if (action === 'insert-sender' && props.onInsertReference) {
                            props.onInsertReference(formatReplyReference(props.from, props.channel!, messageRef()));
                          } else if (action === 'copy') {
                            copyWithFeedback('link', buildMessagePermalink(props.channel!, messageRef()));
                          } else if (action === 'info') {
                            props.onShowInfo?.(props.messageId!);
                          } else if (action === 'references') {
                            props.onShowReferences?.(props.messageId!);
                          } else if (action === 'remove-previews') {
                            props.onRemovePreviews?.(props.messageId!);
                          }
                        },
                      })}
                    >
                      <void-menu-content>
                        <Show when={props.onInsertReference}>
                          <void-menu-item value="insert">Put in message</void-menu-item>
                          <Show when={replyToOthers()}>
                            <void-menu-item value="insert-sender">Reply to @{props.from} only</void-menu-item>
                          </Show>
                        </Show>
                        <void-menu-item value="copy">Copy link to clipboard</void-menu-item>
                        <Show when={props.onShowReferences && props.messageSeq}>
                          <void-menu-item value="references">References</void-menu-item>
                        </Show>
                        <Show when={props.onShowInfo}>
                          <void-menu-item value="info">Message info</void-menu-item>
                        </Show>
                        <Show when={canRemovePreviews()}>
                          <void-menu-item value="remove-previews">Remove preview</void-menu-item>
                        </Show>
                      </void-menu-content>
                    </void-menu>
                  </Show>
                </void-popover-content>
              </void-popover>
            </Show>
            <Show
              when={
                props.showChannelTag &&
                props.channel &&
                props.onNavigateDeepLink &&
                (props.messageSeq || props.messageId != null)
              }
            >
              <void-button size="sm" variant="ghost" aria-label="View in channel" ref={voidEvents('void-button', { 'void-click': openInChannel })}>
                View
              </void-button>
            </Show>
          </div>
        </Show>
      </div>
    </div>
  );
}
