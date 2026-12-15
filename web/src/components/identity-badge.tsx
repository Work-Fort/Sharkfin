// SPDX-License-Identifier: Apache-2.0
import { Show } from 'solid-js';
import { identityTypeLabel, isBotType } from '../lib/identity-type';

interface IdentityBadgeProps {
  type?: string;
  /** Also label people, with a neutral badge. */
  showUsers?: boolean;
}

/** Sender type pill: filled for bots, outlined for agents, none for people. */
export function IdentityBadge(props: IdentityBadgeProps) {
  const label = () => identityTypeLabel(props.type);
  return (
    <Show when={label() ?? (props.showUsers ? props.type : undefined)}>
      {(text) => (
        <void-badge
          size="sm"
          variant={isBotType(props.type) ? 'filled' : 'outline'}
          color={label() ? 'info' : undefined}
        >
          {text()}
        </void-badge>
      )}
    </Show>
  );
}
