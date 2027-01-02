// SPDX-License-Identifier: Apache-2.0
import type { User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { isBotType } from '../lib/identity-type';

/** The name a sender is shown by: a service's as people know it, anyone else's username. */
export function senderName(username: string, type?: string, user?: User): string {
  return (isBotType(type) && user?.displayName) || username;
}

interface SenderAvatarProps {
  username: string;
  type?: string;
  /** Live record from the users store; undefined when the sender is not listed. */
  user?: User;
  size: 'sm' | 'md' | 'lg';
  /** '' where the name is beside it. Default: the username. */
  alt?: string;
  class?: string;
  tabindex?: number;
  'aria-describedby'?: string;
  'aria-hidden'?: 'true';
}

/**
 * Who sent something: the initials of the name shown, in a circle, or the icon a service uploaded as its avatar, in a rounded square.
 * The colour comes from the username, never from the name shown: it is the same with and without `alt`, in every app, and
 * stays when somebody changes their display name.
 * When the icon doesn't load, void-avatar drops `src`, which brings the circle and the initials back.
 */
export function SenderAvatar(props: SenderAvatarProps) {
  return (
    <void-avatar
      class={`sf-sender-avatar${props.class ? ` ${props.class}` : ''}`}
      src={(isBotType(props.type) && props.user?.avatarUrl) || ''}
      color="auto"
      color-key={props.username}
      initials={initialsFor(senderName(props.username, props.type, props.user))}
      alt={props.alt ?? props.username}
      size={props.size}
      tabindex={props.tabindex}
      aria-describedby={props['aria-describedby']}
      aria-hidden={props['aria-hidden']}
    />
  );
}
