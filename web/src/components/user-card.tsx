// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, createUniqueId, type JSX } from 'solid-js';
import type { User, UserMetadata } from '@workfort/sharkfin-client';
import { formatFullTimestamp, formatLocalizedTimestamp, initialsFor } from '../lib/date';
import { userPresenceStatus } from '../lib/dm';
import { presenceLabel, runtimeDetails } from '../lib/user-card';
import { IdentityBadge } from './identity-badge';

interface UserCardProps {
  username: string;
  type?: string;
  /** Live record from the users store; undefined when the sender is not listed. */
  user?: User;
  /** `sender_metadata` recorded on the message. */
  recordedMetadata?: UserMetadata;
}

/** Identity, live presence, and the model and runtime behind a message. */
export function UserCard(props: UserCardProps) {
  const type = () => {
    const t = props.type ?? props.user?.type;
    return t === 'id-token' ? 'user' : t;
  };
  const details = createMemo(() => runtimeDetails(props.recordedMetadata, props.user?.metadata));

  return (
    <div class="sf-user-card">
      <div class="sf-user-card__head">
        <void-avatar size="sm" initials={initialsFor(props.username)} alt="" aria-hidden="true" />
        <span class="sf-user-card__name">{props.username}</span>
        <IdentityBadge type={type()} showUsers />
      </div>
      <Show when={props.user}>
        {(user) => (
          <div class="sf-user-card__presence">
            <div class="sf-user-card__status">
              <void-status-dot status={userPresenceStatus(user())} aria-hidden="true" />
              <span>{presenceLabel(user())}</span>
              <Show when={user().workItem}>
                <span class="sf-user-card__work-item">{user().workItem}</span>
              </Show>
            </div>
            <Show when={formatLocalizedTimestamp(user().lastSeen ?? '')}>
              {(seen) => (
                <div class="sf-muted">
                  Last seen{' '}
                  <time dateTime={user().lastSeen} title={formatFullTimestamp(user().lastSeen!)}>
                    {seen()}
                  </time>
                </div>
              )}
            </Show>
          </div>
        )}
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
            <Show when={d().currentModel}>
              {(model) => <div class="sf-user-card__current">Currently: {model()}</div>}
            </Show>
          </div>
        )}
      </Show>
    </div>
  );
}

interface UserHoverCardProps extends UserCardProps {
  /** Builds the one element that opens the card. Gets the id describing it while open. */
  trigger: (describedBy: () => string | undefined) => JSX.Element;
}

/** Shows the UserCard in the top layer on hover or focus of its trigger. */
export function UserHoverCard(props: UserHoverCardProps) {
  const id = createUniqueId();
  const [open, setOpen] = createSignal(false);
  return (
    <void-hover-card
      side="bottom"
      align="start"
      on:void-open={() => setOpen(true)}
      on:void-close={() => setOpen(false)}
    >
      <void-hover-card-trigger>{props.trigger(() => (open() ? id : undefined))}</void-hover-card-trigger>
      <void-hover-card-content>
        {/* Rendered on demand: a long history holds two cards per message group. */}
        <Show when={open()}>
          <div id={id}>
            <UserCard
              username={props.username}
              type={props.type}
              user={props.user}
              recordedMetadata={props.recordedMetadata}
            />
          </div>
        </Show>
      </void-hover-card-content>
    </void-hover-card>
  );
}
