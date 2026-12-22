// SPDX-License-Identifier: Apache-2.0
import { Show, onSettled } from 'solid-js';
import { hostMuted, watchAppMuted, watchHostNotificationsMuted } from '../lib/sound';
import { voidEvents } from '../lib/void-events';

interface SoundToggleButtonProps {
  enabled: boolean;
  showLabel?: boolean;
  onToggle: () => void;
}

export const HOST_MUTED_LABEL = 'Muted in WorkFort settings';

export function SoundToggleButton(props: SoundToggleButtonProps) {
  onSettled(() => watchHostNotificationsMuted());
  onSettled(() => watchAppMuted());

  // While Scope mutes notifications the button shows muted and is inert:
  // sound is managed in WorkFort settings then, and Sharkfin's stored preference stays as is.
  const enabled = () => props.enabled && !hostMuted();
  const label = () => {
    if (hostMuted()) return HOST_MUTED_LABEL;
    return props.enabled ? 'Mute notification sound' : 'Muted: enable notification sound (plays preview)';
  };

  return (
    <void-button
      variant="ghost"
      size="sm"
      class="sf-sound-toggle"
      aria-label={label()}
      aria-pressed={enabled() ? 'true' : 'false'}
      aria-disabled={hostMuted() ? 'true' : undefined}
      title={label()}
      ref={voidEvents('void-button', {
        'void-click': () => {
          if (!hostMuted()) props.onToggle();
        },
      })}
    >
      <Show
        when={enabled()}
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
        <span class="sf-standalone__sound-label">{enabled() ? 'Sound' : 'Muted'}</span>
      </Show>
    </void-button>
  );
}
