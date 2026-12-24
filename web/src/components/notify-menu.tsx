// SPDX-License-Identifier: Apache-2.0
import { For, Show } from 'solid-js';
import type { NotifyLevel } from '@workfort/sharkfin-client';
import { voidEvents } from '../lib/void-events';

const LEVELS: { value: NotifyLevel; label: string }[] = [
  { value: 'all', label: 'All messages' },
  { value: 'mentions', label: 'Mentions only' },
  { value: 'none', label: 'Muted' },
];

interface NotifyMenuProps {
  /** Accessible name of the menu. */
  label: string;
  level: NotifyLevel;
  critical: boolean;
  /** Left out for a DM, which has no levels to choose from. Resolves to whether the change was saved. */
  onLevelChange?: (level: NotifyLevel) => Promise<boolean>;
  onCriticalChange?: (critical: boolean) => Promise<boolean>;
}

/** The notification settings of one channel or DM, behind a button that names the current one. */
export function NotifyMenu(props: NotifyMenuProps) {
  const muted = () => props.level === 'none';
  const current = () =>
    props.critical && !muted() ? 'Critical' : LEVELS.find((l) => l.value === props.level)?.label;
  let group: (HTMLElement & { value: string }) | undefined;
  let toggle: (HTMLElement & { checked: boolean }) | undefined;

  const changeLevel = async (value: string) => {
    const next = LEVELS.find((l) => l.value === value)?.value;
    if (!next || next === props.level) return;
    if ((await props.onLevelChange?.(next)) === false && group) group.value = props.level;
  };
  const changeCritical = async (critical: boolean) => {
    if ((await props.onCriticalChange?.(critical)) === false && toggle) toggle.checked = props.critical;
  };

  return (
    <void-popover side="bottom" align="end">
      <void-popover-trigger>
        <void-button class="sf-main__notify" size="sm" variant="outline" aria-label={`${props.label}: ${current()}`}>
          {current()}
          <svg class="sf-notify-menu__chevron" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
            <path d="m4 6 4 4 4-4" />
          </svg>
        </void-button>
      </void-popover-trigger>
      <void-popover-content>
        <div class="sf-notify-menu">
          <Show when={props.onLevelChange}>
            <void-radio-group
              label="Notify me about"
              value={props.level}
              ref={[
                (el: HTMLElement & { value: string }) => (group = el),
                voidEvents('void-radio-group', { 'void-change': (e) => void changeLevel(e.detail.value) }),
              ]}
            >
              <For each={LEVELS}>{(l) => <void-radio size="sm" value={l.value}>{l.label}</void-radio>}</For>
            </void-radio-group>
            <void-divider />
          </Show>
          <Show when={props.onCriticalChange}>
            <void-switch
              size="sm"
              block
              checked={props.critical || undefined}
              disabled={muted() || undefined}
              ref={[
                (el: HTMLElement & { checked: boolean }) => (toggle = el),
                voidEvents('void-switch', { 'void-change': (e) => void changeCritical(e.detail.checked) }),
              ]}
            >
              Critical alerts
            </void-switch>
            <div class="sf-notify-menu__hint">
              {muted() ? 'Muted: critical alerts are silent too.' : 'Delivered at once, with their own sound.'}
            </div>
          </Show>
        </div>
      </void-popover-content>
    </void-popover>
  );
}
