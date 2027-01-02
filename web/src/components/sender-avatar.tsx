// SPDX-License-Identifier: Apache-2.0
import type { User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { isBotType } from '../lib/identity-type';

/** The name a sender is shown by: a service's as people know it, anyone else's username. */
export function senderName(username: string, type?: string, user?: User): string {
  return (isBotType(type) && user?.displayName) || username;
}

/** The name a person's picture stands for: their display name. */
export function personName(username: string, user?: User): string {
  return user?.displayName || username;
}

interface PersonAvatarProps {
  username: string;
  user?: User;
  size: 'sm' | 'md' | 'lg';
  /** Draws the presence dot. */
  status?: 'online' | 'away' | 'offline';
  class?: string;
  tabindex?: number;
  'aria-describedby'?: string;
  'aria-hidden'?: 'true';
}

/**
 * Someone's picture, or their initials on a color. The color comes from the username, never from the display name:
 * it is the same in every app, and stays when somebody changes their display name.
 */
export function PersonAvatar(props: PersonAvatarProps) {
  const name = () => personName(props.username, props.user);
  return (
    <void-avatar
      class={props.class}
      color="auto"
      color-key={props.username}
      src={props.user?.avatarUrl ?? ''}
      initials={initialsFor(name())}
      alt={name()}
      status={props.status}
      size={props.size}
      tabindex={props.tabindex}
      aria-describedby={props['aria-describedby']}
      aria-hidden={props['aria-hidden']}
    />
  );
}

interface SenderAvatarProps extends PersonAvatarProps {
  type?: string;
}

/**
 * Who sent something: as PersonAvatar, but the icon a service uploaded is in a rounded square.
 * When the icon doesn't load, void-avatar drops `src`, which brings the circle and the initials back.
 */
export function SenderAvatar(props: SenderAvatarProps) {
  return (
    <PersonAvatar
      class={`sf-sender-avatar${isBotType(props.type) ? ' sf-sender-avatar--service' : ''}${props.class ? ` ${props.class}` : ''}`}
      username={props.username}
      user={props.user}
      size={props.size}
      status={props.status}
      tabindex={props.tabindex}
      aria-describedby={props['aria-describedby']}
      aria-hidden={props['aria-hidden']}
    />
  );
}
