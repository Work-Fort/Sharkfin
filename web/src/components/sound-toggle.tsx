// SPDX-License-Identifier: Apache-2.0
import { Show } from 'solid-js';

interface SoundToggleButtonProps {
  enabled: boolean;
  showLabel?: boolean;
  onToggle: () => void;
}

export function SoundToggleButton(props: SoundToggleButtonProps) {
  const label = () => (props.enabled ? 'Mute notification sound' : 'Muted: enable notification sound (plays preview)');

  return (
    <void-button
      variant="ghost"
      size="sm"
      class="sf-sound-toggle"
      aria-label={label()}
      aria-pressed={props.enabled ? 'true' : 'false'}
      title={label()}
      on:void-click={() => props.onToggle()}
    >
      <Show
        when={props.enabled}
        fallback={
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
            <line x1="22" y1="9" x2="16" y2="15" />
            <line x1="16" y1="9" x2="22" y2="15" />
          </svg>
        }
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
          <path d="M15.54 8.46a5 5 0 0 1 0 7.07" />
          <path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
        </svg>
      </Show>
      <Show when={props.showLabel}>
        <span class="sf-standalone__sound-label">{props.enabled ? 'Sound' : 'Muted'}</span>
      </Show>
    </void-button>
  );
}
