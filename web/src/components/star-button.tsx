// SPDX-License-Identifier: Apache-2.0
import { stopNativeClick } from '../lib/stop-click';
import { voidEvents } from '../lib/void-events';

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
        stopNativeClick,
        voidEvents('void-button', {
          'void-click': (e) => {
            e.stopPropagation();
            props.onToggle(!props.starred);
          },
        }),
      ]}
    >
      <svg width="14" height="14" viewBox="0 0 24 24" fill={props.starred ? 'currentColor' : 'none'} stroke="currentColor" stroke-width="2" stroke-linejoin="round" aria-hidden="true">
        <path d="M12 2.5l2.9 5.9 6.6 1-4.8 4.6 1.1 6.5L12 17.4l-5.8 3.1 1.1-6.5-4.8-4.6 6.6-1z" />
      </svg>
    </void-button>
  );
}
