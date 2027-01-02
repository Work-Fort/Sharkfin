// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, createUniqueId, onCleanup } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Handle, User, UserMetadata } from '@workfort/sharkfin-client';
import { formatPresence } from '@workfort/ui/profile';
import { formatFullTimestamp, formatLocalizedTimestamp } from '../lib/date';
import { sharedIdentityType } from '../lib/identity-type';
import { runtimeDetails } from '../lib/user-card';
import { holdTargetOf, isOpenHold } from '../lib/holds';
import type { HoldStore } from '../stores/holds';
import { AgentHold } from './agent-hold';
import { IdentityBadge } from './identity-badge';
import { SenderAvatar } from './sender-avatar';
import { StatusGlyph } from './status-emoji';
import { carryHover } from '../lib/carry-hover';
import { domEvent, voidEvents } from '../lib/void-events';

interface UserCardProps {
  username: string;
  type?: string;
  /** Live record from the users store; undefined when the sender is not listed. */
  user?: User;
  /** `sender_metadata` recorded on the message. */
  recordedMetadata?: UserMetadata;
  /** Holds and releases the sender; missing hides the controls. */
  agentControl?: HoldStore;
  /** The message this card is on, which a hold refers to. */
  messageId?: number;
  /** The card is for someone mentioned in a message, not for its sender. */
  mentioned?: boolean;
  /** Role handle this user was mentioned by. */
  heldHandle?: string;
}

/** What a card says about a name with nobody to show: as the shared card does, without the @. */
function NameOnly(props: { name: string; text: string }) {
  return (
    <>
      <span class="sf-user-card__name">{props.name}</span>
      <div class="sf-muted">{props.text}</div>
    </>
  );
}

/** Identity, live presence, and the model and runtime behind a message. */
export function UserCard(props: UserCardProps) {
  // Who they are now: an admin can change the type, and presence has different words for each.
  const type = () => sharedIdentityType(props.user?.type || props.type);
  // Only what the message itself recorded: workers share a username, so it cannot tell which one to hold.
  const holdTarget = () => (props.agentControl?.visible() && props.messageId != null ? holdTargetOf(props.recordedMetadata) : undefined);
  const openHold = () => {
    const target = holdTarget();
    const hold = target && props.agentControl?.view(target)?.hold;
    return hold && isOpenHold(hold) ? hold : undefined;
  };
  const presence = () =>
    formatPresence(props.user && { type: type(), online: props.user.online, state: props.user.state, holdState: openHold()?.state });
  const details = createMemo(() => runtimeDetails(props.recordedMetadata, props.user?.metadata));

  return (
    <div class="sf-user-card">
      <Show when={props.user || props.type} fallback={<NameOnly name={props.username} text="No details available" />}>
        <div class="sf-user-card__head">
          <SenderAvatar
            size="lg"
            username={props.username}
            type={type()}
            user={props.user}
            status={presence()?.tone}
            aria-hidden="true"
          />
          <div class="sf-user-card__who">
            <div class="sf-user-card__title">
              <span class="sf-user-card__name">{props.username}</span>
              <IdentityBadge type={type()} showUsers />
            </div>
            <Show when={presence()}>
              {(shown) => (
                <div class="sf-user-card__status">
                  <void-status-dot status={shown().tone} aria-hidden="true" />
                  <span>{shown().label}</span>
                  <Show when={props.user?.workItem}>
                    <span class="sf-user-card__work-item">{props.user!.workItem}</span>
                  </Show>
                </div>
              )}
            </Show>
          </div>
        </div>
        <Show when={props.user?.status}>
          {(status) => (
            <div class="sf-user-card__phrase">
              <span class="sf-status-emoji">
                <StatusGlyph status={status()} />
              </span>
              <span>{status().text}</span>
            </div>
          )}
        </Show>
        <Show when={props.heldHandle}>
          {(slug) => <div class="sf-user-card__handle sf-muted">Holds @{slug()}</div>}
        </Show>
        <Show when={formatLocalizedTimestamp(props.user?.lastSeen ?? '')}>
          {(seen) => (
            <div class="sf-muted">
              Last seen{' '}
              <time datetime={props.user!.lastSeen} title={formatFullTimestamp(props.user!.lastSeen!)}>
                {seen()}
              </time>
            </div>
          )}
        </Show>
      </Show>
      <Show when={holdTarget()} keyed>
        {(target) => <AgentHold control={props.agentControl!} target={target} messageId={props.messageId!} username={props.username} />}
      </Show>
      <Show when={details()}>
        {(d) => (
          <div class="sf-user-card__runtime" data-source={d().source}>
            <div class="sf-muted">
              {d().source === 'message'
                ? 'When this message was sent'
                : props.mentioned
                  ? 'Current'
                  : 'Current, not recorded for this message'}
            </div>
            <dl class="sf-user-card__rows">
              <For each={d().rows}>
                {(row) => (
                  <div class="sf-user-card__row">
                    <dt>{row.label}</dt>
                    <dd>{row.value}</dd>
                  </div>
                )}
              </For>
            </dl>
            <Show when={d().currentModel || d().currentRequested}>
              <div class="sf-user-card__current">
                Currently: {[d().currentModel, d().currentRequested && `requested ${d().currentRequested}`]
                  .filter(Boolean)
                  .join(', ')}
              </div>
            </Show>
          </div>
        )}
      </Show>
    </div>
  );
}

interface HoverCardProps {
  /** Builds the one element that opens the card. Gets the id describing it while open. */
  trigger: (describedBy: () => string | undefined) => JSX.Element;
  /** False: only the trigger is in the page until this turns true. Default true. */
  ready?: boolean;
}

/** Shows its children in the top layer on hover or focus of the trigger. */
function HoverCard(props: HoverCardProps & { children: JSX.Element }) {
  const id = createUniqueId();
  const [open, setOpen] = createSignal(false);
  // Made once: the card goes around the element already in the page.
  const trigger = props.trigger(() => (open() ? id : undefined));
  const hover = carryHover();
  // A finger can't hover: a tap opens the card, and the next one elsewhere closes it.
  let card: (HTMLElement & { open: boolean }) | undefined;
  /** Opened by a tap: the mouse events made of it, and a focus that was never there, don't close it. */
  let tapped = false;
  let stopWaiting = () => {};
  onCleanup(() => stopWaiting());
  const onTap = domEvent('pointerup', (e) => {
    if (e.pointerType !== 'touch') return;
    // After the mouse events the browser makes of the tap, and once the card is around its trigger.
    const timer = setTimeout(() => {
      if (!card) return;
      tapped = true;
      card.open = true;
      const away = (ev: Event) => {
        if (card && ev.composedPath().includes(card)) return;
        stopWaiting();
        tapped = false;
        if (card) card.open = false;
      };
      stopWaiting();
      document.addEventListener('pointerdown', away, true);
      stopWaiting = () => document.removeEventListener('pointerdown', away, true);
    }, 50);
    stopWaiting();
    stopWaiting = () => clearTimeout(timer);
  });
  if (trigger instanceof HTMLElement) onTap(trigger);
  const onCard = voidEvents('void-hover-card', {
    'void-open': () => setOpen(true),
    'void-close': (e) => {
      if (tapped && (e.detail.reason === 'hover' || e.detail.reason === 'blur')) e.preventDefault();
      else {
        tapped = false;
        setOpen(false);
      }
    },
  });
  return (
    <Show when={props.ready ?? true} fallback={<span class="sf-lazy-trigger sf-lazy-trigger--card" ref={hover.bare}>{trigger}</span>}>
      <void-hover-card
        side="bottom"
        align="start"
        ref={(el) => {
          card = el;
          onCard(el);
          hover.mounted(el);
        }}
      >
        <void-hover-card-trigger>{trigger}</void-hover-card-trigger>
        {/* A mention can sit inside a link: clicking its card must not follow it. */}
        {/* Native: stopPropagation must also keep the click from a link's own native listener. */}
        <void-hover-card-content
          ref={domEvent('click', (e) => {
            e.preventDefault();
            e.stopPropagation();
          })}
        >
          {/* Rendered on demand: a long history holds two cards per message group, and one per mention. */}
          <Show when={open()}>
            <div id={id}>{props.children}</div>
          </Show>
        </void-hover-card-content>
      </void-hover-card>
    </Show>
  );
}

/** The sender's UserCard, on hover or focus of its trigger. */
export function UserHoverCard(props: UserCardProps & HoverCardProps) {
  return (
    <HoverCard trigger={props.trigger} ready={props.ready}>
      <UserCard
        username={props.username}
        type={props.type}
        user={props.user}
        recordedMetadata={props.recordedMetadata}
        agentControl={props.agentControl}
        messageId={props.messageId}
      />
    </HoverCard>
  );
}

interface MentionHoverCardProps extends HoverCardProps {
  /** The mentioned name: a username, or the slug of `handle`. */
  name: string;
  /** Set when the mention addresses a role: the card shows whoever holds it. */
  handle?: Handle;
  usersByName?: ReadonlyMap<string, User>;
}

/** The card of a mentioned user, or of the current holder of a mentioned role handle. */
export function MentionHoverCard(props: MentionHoverCardProps) {
  const username = () => (props.handle ? props.handle.holder : props.name);
  return (
    <HoverCard trigger={props.trigger} ready={props.ready}>
      <Show
        when={username()}
        fallback={
          <div class="sf-user-card">
            <NameOnly name={props.name} text="Nobody holds this role right now" />
          </div>
        }
      >
        {(name) => (
          <UserCard
            username={name()}
            user={props.usersByName?.get(name())}
            mentioned
            heldHandle={props.handle?.slug}
          />
        )}
      </Show>
    </HoverCard>
  );
}
