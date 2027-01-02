// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, createUniqueId } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Handle, User, UserMetadata } from '@workfort/sharkfin-client';
import type { IdentityCard, ProfileCardProps } from '@workfort/ui/profile';
import { isBotType, sharedIdentityType } from '../lib/identity-type';
import { liveRuntime, runtimeDetails } from '../lib/user-card';
import { holdTargetOf, isOpenHold } from '../lib/holds';
import type { HoldStore } from '../stores/holds';
import { AgentHold } from './agent-hold';
import { SharedProfile } from './shared-profile';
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
}

/** What the shared card shows about someone. Only a service has a picture of its own. */
function identityCard(username: string, type: string | undefined, user: User | undefined, more: Partial<IdentityCard> = {}): ProfileCardProps {
  // Who they are now: an admin can change the type, and presence has different words for each.
  const current = user?.type || type;
  if (!current && !user) return { kind: 'unknown', name: username };
  return {
    type: sharedIdentityType(current),
    username,
    avatarUrl: isBotType(current) ? user?.avatarUrl : undefined,
    presence: user && { online: user.online, state: user.state },
    workItem: user?.workItem,
    lastSeen: user?.lastSeen,
    ...more,
  };
}

/** The shared card of a message's sender, with what only Chat knows: the hold, and the model and runtime behind the message. */
export function UserCard(props: UserCardProps) {
  // Only what the message itself recorded: workers share a username, so it cannot tell which one to hold.
  const holdTarget = () => (props.agentControl?.visible() && props.messageId != null ? holdTargetOf(props.recordedMetadata) : undefined);
  const openHold = () => {
    const target = holdTarget();
    const hold = target && props.agentControl?.view(target)?.hold;
    return hold && isOpenHold(hold) ? hold : undefined;
  };
  const card = () => {
    const user = props.user;
    return identityCard(props.username, props.type, user, {
      presence: user && { online: user.online, state: user.state, holdState: openHold()?.state },
    });
  };
  const details = createMemo(() => runtimeDetails(props.recordedMetadata, props.user?.metadata));

  return (
    <div class="sf-user-card">
      <SharedProfile card={card()} />
      <Show when={holdTarget()} keyed>
        {(target) => <AgentHold control={props.agentControl!} target={target} messageId={props.messageId!} username={props.username} />}
      </Show>
      <Show when={details()}>
        {(d) => (
          <div class="sf-user-card__runtime" data-source={d().source}>
            <div class="sf-muted">
              {d().source === 'message' ? 'When this message was sent' : 'Current, not recorded for this message'}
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
  const onCard = voidEvents('void-hover-card', { 'void-open': () => setOpen(true), 'void-close': () => setOpen(false) });
  return (
    <Show when={props.ready ?? true} fallback={<span class="sf-lazy-trigger sf-lazy-trigger--card" ref={hover.bare}>{trigger}</span>}>
      <void-hover-card
        side="bottom"
        align="start"
        ref={(el) => {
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

/** The shared card of a mentioned user, or of the current holder of a mentioned role handle. */
export function MentionHoverCard(props: MentionHoverCardProps) {
  const card = (): ProfileCardProps => {
    const username = props.handle ? props.handle.holder : props.name;
    if (!username) return { kind: 'unheld', handle: props.name };
    const user = props.usersByName?.get(username);
    return identityCard(username, undefined, user, { heldHandle: props.handle?.slug, live: liveRuntime(user?.metadata) });
  };
  return (
    <HoverCard trigger={props.trigger} ready={props.ready}>
      <div class="sf-user-card">
        <SharedProfile card={card()} />
      </div>
    </HoverCard>
  );
}
