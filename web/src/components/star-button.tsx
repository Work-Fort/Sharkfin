// SPDX-License-Identifier: Apache-2.0
import { iconOnly } from '../lib/button-state';
import { stopNativeClick } from '../lib/stop-click';
import { voidEvents } from '../lib/void-events';
import { StarIcon } from './star-icon';

interface StarButtonProps {
  /** Conversation as shown to the user, such as "#general" or "DM with @kazw". */
  label: string;
  starred: boolean;
  class?: string;
  onToggle: (starred: boolean) => void;
}

export function StarButton(props: StarButtonProps) {
  const action = () => `${props.starred ? 'Unstar' : 'Star'} ${props.label}`;
  return (
    <void-button
      size="sm"
      variant="ghost"
      class={`${props.class ?? 'sf-star'}${props.starred ? ' sf-star--on' : ''}`}
      aria-label={action()}
      aria-pressed={props.starred ? 'true' : 'false'}
      title={action()}
      ref={[
        iconOnly,
        stopNativeClick,
        voidEvents('void-button', {
          'void-click': (e) => {
            e.stopPropagation();
            props.onToggle(!props.starred);
          },
        }),
      ]}
    >
      <StarIcon filled={props.starred} />
    </void-button>
  );
}
