// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onSettled, untrack } from 'solid-js';
import type { Channel, DM, DecisionItem, DecisionsScope, User } from '@workfort/sharkfin-client';
import { watchBottomList } from '../lib/bottom-list';
import { channelLabelOf } from '../lib/channel-tree';
import { formatLocalizedTimestamp, formatTimestampForSpeech, formatTimestampTooltip } from '../lib/date';
import type { DeepLinkTarget } from '../lib/deeplink';
import { navUrl } from '../lib/nav-history';
import { parseQuestion, questionMediaIds } from '../lib/question';
import { isBotType } from '../lib/identity-type';
import { voidEvents } from '../lib/void-events';
import type { DecisionsStore } from '../stores/decisions';
import { MessageAttachments, type RefreshLink } from './attachments';
import { IdentityBadge } from './identity-badge';
import { QuestionCard } from './question-card';
import { SenderAvatar, senderName } from './sender-avatar';

interface DecisionsPageProps {
  store: DecisionsStore;
  channels: Channel[];
  dms: DM[];
  currentUsername?: string;
  currentUserType?: string;
  /** Who sent a card, by username. */
  usersByName?: ReadonlyMap<string, User>;
  refreshLink?: RefreshLink;
  onNavigateDeepLink: (target: DeepLinkTarget) => void;
}

/** A tab's name, shown short on a phone; screen readers get the full one at any width. */
function TabLabel(props: { full: string; short: string }) {
  return (
    <>
      <span class="sf-decisions__tab-full">{props.full}</span>
      <span class="sf-decisions__tab-short" aria-hidden="true">{props.short}</span>
    </>
  );
}

const EMPTY: Record<DecisionsScope, string> = {
  for_me: 'No open decisions waiting on you.',
  untargeted: 'No open decisions in your channels.',
  sent: 'No open decisions sent by you.',
};

/** The open question and checklist cards that wait for the reader, answered in place, and those they sent. */
export function DecisionsPage(props: DecisionsPageProps) {
  // Only people can answer a card that names nobody, and only in their channels.
  const hasChannelsTab = () =>
    props.store.scope() === 'untargeted' || ((props.currentUserType ?? 'user') === 'user' && props.channels.some((c) => c.member));

  const label = (d: DecisionItem) => {
    const dm = props.dms.find((x) => x.channel === d.message.channel);
    if (dm) return `@${dm.participant ?? dm.participants.join(', ')}`;
    const known = props.channels.some((c) => c.name === d.message.channel);
    return `#${known ? channelLabelOf(props.channels, d.message.channel) : (d.channelDisplayName ?? d.message.channel)}`;
  };

  function Card(p: { decision: DecisionItem }) {
    const message = () => p.decision.message;
    const prompt = createMemo(() => {
      const q = parseQuestion(message().metadata);
      // The server lists a card for the reader by identity: it may name them by an earlier username.
      const me = props.currentUsername;
      return q && me && props.store.scope() === 'for_me' && !q.for?.includes(me) ? { ...q, for: [me] } : q;
    });
    /** Files the card does not show, as in the channel: it has every picture of the message. */
    const listedFiles = createMemo(() => {
      const shown = questionMediaIds(prompt(), message().attachments);
      return (message().attachments ?? []).filter((a) => !shown.has(a.id));
    });
    const [withdrawing, setWithdrawing] = createSignal(false);
    const [withdrawFailed, setWithdrawFailed] = createSignal(false);
    async function withdraw(): Promise<void> {
      if (withdrawing()) return;
      setWithdrawing(true);
      setWithdrawFailed(false);
      try {
        await props.store.withdraw(message().id!);
      } catch {
        setWithdrawFailed(true);
      } finally {
        setWithdrawing(false);
      }
    }
    const sender = () => ({
      name: message().from,
      type: message().fromType,
      user: props.usersByName?.get(message().from),
      sentAt: message().sentAt,
    });
    const target = (): DeepLinkTarget => ({
      channel: message().channel,
      ...(message().seq != null ? { seq: message().seq } : { messageId: message().id }),
    });
    return (
      <div
        class="sf-decisions__item"
        role="listitem"
        data-message-id={message().id}
        data-leaving={props.store.leaving().has(message().id!) ? 'true' : undefined}
        inert={props.store.leaving().has(message().id!) || undefined}
      >
        <div class="sf-decisions__body">
          <div class="sf-decisions__context">
            <a
              class="sf-decisions__channel"
              href={navUrl({ view: 'channel', channel: message().channel }, window.location)}
              onClick={(e) => {
                // Leave "open in a new tab" to the browser.
                if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                props.onNavigateDeepLink({ channel: message().channel });
              }}
            >
              {label(p.decision)}
            </a>
            <time
              class="sf-muted"
              datetime={message().sentAt}
              title={formatTimestampTooltip(message().sentAt)}
              aria-label={formatTimestampForSpeech(message().sentAt)}
            >
              {formatLocalizedTimestamp(message().sentAt)}
            </time>
            <void-spacer />
            <void-button
              size="sm"
              variant="outline"
              ref={voidEvents('void-button', { 'void-click': () => props.onNavigateDeepLink(target()) })}
            >
              View in channel
            </void-button>
            <Show when={props.store.scope() === 'sent'}>
              <void-button
                size="sm"
                variant="outline"
                disabled={withdrawing()}
                ref={voidEvents('void-button', { 'void-click': () => void withdraw() })}
              >
                Withdraw
              </void-button>
            </Show>
          </div>
          <Show when={isBotType(sender().type)}>
            <div class="sf-decisions__sender">
              <SenderAvatar username={sender().name} type={sender().type} user={sender().user} size="sm" alt="" aria-hidden="true" />
              <span class="sf-decisions__sender-name">{senderName(sender().name, sender().type, sender().user)}</span>
              <IdentityBadge type={sender().type} />
            </div>
          </Show>
          <Show when={withdrawFailed()}>
            <div class="sf-decisions__notice" role="alert">Could not withdraw decision.</div>
          </Show>
          <Show when={prompt()} fallback={<div class="sf-msg__text">{message().body}</div>}>
            {(q) => (
              <QuestionCard
                messageId={message().id}
                prompt={q()}
                responses={message().promptResponses}
                checklistState={message().checklistState}
                onToggleChecklist={props.store.toggleChecklist}
                onAnswer={props.store.answerQuestion}
                currentUsername={props.currentUsername}
                currentUserType={props.currentUserType}
                attachments={message().attachments}
                refreshLink={props.refreshLink}
                group={`decision-${message().id}`}
                sender={sender()}
                onNavigateDeepLink={props.onNavigateDeepLink}
                displayNameOf={(u) => props.usersByName?.get(u)?.displayName}
                fallback={<div class="sf-msg__text">{message().body}</div>}
              />
            )}
          </Show>
          <Show when={listedFiles().length > 0}>
            <MessageAttachments
              attachments={listedFiles()}
              group={`decision-${message().id}`}
              refreshLink={props.refreshLink}
              sender={sender()}
              onNavigateDeepLink={props.onNavigateDeepLink}
            />
          </Show>
        </div>
      </div>
    );
  }

  /** The cards of one tab, scrolled as a chat is: it starts at the bottom, with the newest or the oldest one. */
  function List() {
    let scroller!: HTMLDivElement;
    let content!: HTMLDivElement;
    let settle: (() => void) | undefined;
    /** What is above the cards shown. */
    const further = () => (props.store.newestFirst() ? 'older' : 'newer');
    const canLoadOlder = () => props.store.hasMore() && !props.store.failed() && !props.store.loading() && !props.store.loadingMore();
    onSettled(() => {
      const watch = watchBottomList(scroller, content, {
        rows: '.sf-decisions__item:not([data-leaving])',
        canLoadOlder: () => untrack(canLoadOlder),
        loadOlder: () => void props.store.loadMore(),
      });
      settle = watch.settle;
      return () => {
        settle = undefined;
        watch.stop();
      };
    });
    // The reader may be at the top already when more cards can be loaded again. Not before the cards have their size.
    createEffect(canLoadOlder, (can) => {
      if (!can) return;
      const frame = requestAnimationFrame(() => settle?.());
      return () => cancelAnimationFrame(frame);
    });
    return (
      <>
        <Show when={props.store.failed()}>
          <div class="sf-decisions__notice sf-decisions__notice--list" role="alert">
            <span>Could not load decisions.</span>
            <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => void props.store.refresh() })}>
              Try again
            </void-button>
          </div>
        </Show>
        <div ref={scroller} class="sf-decisions__scroll" role="region" aria-label="Decisions" tabindex="0">
          <div ref={content} class="sf-decisions__content">
            <Show when={props.store.hasMore() && !props.store.failed()}>
              <void-button
                class="sf-decisions__more"
                size="sm"
                variant="outline"
                disabled={props.store.loadingMore()}
                ref={voidEvents('void-button', { 'void-click': () => void props.store.loadMore() })}
              >
                {props.store.loadingMore() ? `Loading ${further()}…` : `Load ${further()}`}
              </void-button>
            </Show>
            <Show when={props.store.items().length > 0}>
              <div class="sf-decisions__list" role="list" aria-label="Decisions">
                <For each={props.store.items()} keyed={(d) => d.message.id}>
                  {(d) => <Card decision={d()} />}
                </For>
              </div>
            </Show>
            <Show when={!props.store.failed() && !props.store.loading() && props.store.items().length === 0}>
              <void-empty class="sf-decisions__empty">
                <p>{EMPTY[props.store.scope()]}</p>
              </void-empty>
            </Show>
          </div>
        </div>
      </>
    );
  }

  /** A list of its own for each order, so that it starts at its bottom. */
  const Cards = () => <Show when={props.store.newestFirst()} fallback={<List />}><List /></Show>;

  return (
    <>
      <div class="sf-main__header">
        <h2 class="sf-main__channel-name sf-decisions__title">Decisions</h2>
        <void-spacer />
        <void-switch
          class="sf-decisions__order"
          size="sm"
          checked={props.store.newestFirst()}
          ref={voidEvents('void-switch', { 'void-change': (e) => props.store.setNewestFirst(e.detail.checked) })}
        >
          Newest first
        </void-switch>
      </div>
      <void-divider />
      <div class="sf-decisions">
        <void-tabs
          size="lg"
          activation="auto"
          value={props.store.scope()}
          ref={voidEvents('void-tabs', {
            'void-change': (e) => {
              const value = e.detail?.value;
              if (typeof value === 'string' && Object.hasOwn(EMPTY, value)) props.store.setScope(value as DecisionsScope);
            },
          })}
        >
          <void-tabs-list>
            <void-tabs-trigger value="for_me">For you</void-tabs-trigger>
            <Show when={hasChannelsTab()}>
              <void-tabs-trigger value="untargeted"><TabLabel full="Open in your channels" short="Channels" /></void-tabs-trigger>
            </Show>
            <void-tabs-trigger value="sent"><TabLabel full="Sent by you" short="Sent" /></void-tabs-trigger>
          </void-tabs-list>
          <void-tabs-content value="for_me">
            <Show when={props.store.scope() === 'for_me'}><Cards /></Show>
          </void-tabs-content>
          <Show when={hasChannelsTab()}>
            <void-tabs-content value="untargeted">
              <Show when={props.store.scope() === 'untargeted'}><Cards /></Show>
            </void-tabs-content>
          </Show>
          <void-tabs-content value="sent">
            <Show when={props.store.scope() === 'sent'}><Cards /></Show>
          </void-tabs-content>
        </void-tabs>
      </div>
    </>
  );
}
