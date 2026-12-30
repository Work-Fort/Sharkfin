// SPDX-License-Identifier: Apache-2.0
import { createSignal, Show } from 'solid-js';
import { stopNativeClick } from '../lib/stop-click';
import { voidEvents } from '../lib/void-events';

interface ChannelOrderMenuProps {
  canMoveUp: boolean;
  canMoveDown: boolean;
  canReset: boolean;
  onMoveUp: () => void;
  onMoveDown: () => void;
  onReset: () => void;
}

/** The options of a sub-channel's row, for sorting it without dragging. */
export function ChannelOrderMenu(props: ChannelOrderMenuProps) {
  // The items are only rendered while open: a long list has one of these in every sub-channel's row.
  const [open, setOpen] = createSignal(false);
  let menuEl: HTMLElement | undefined;

  const handleOpen = () => {
    setOpen(true);
    // There was no item to focus yet when it opened.
    requestAnimationFrame(() => menuEl?.querySelector<HTMLElement>('void-dropdown-menu-item:not([disabled])')?.focus());
  };
  const run = (action: string) => {
    if (action === 'up') props.onMoveUp();
    else if (action === 'down') props.onMoveDown();
    else if (action === 'reset') props.onReset();
    // Moving the row takes the focus off its button. After the menu has closed and the row has moved, put it back.
    requestAnimationFrame(() => menuEl?.querySelector<HTMLElement>('void-button')?.focus({ preventScroll: true }));
  };

  return (
    <void-dropdown-menu
      class="sf-channel__menu"
      align="end"
      ref={[
        (el: HTMLElement) => (menuEl = el),
        stopNativeClick,
        voidEvents('void-dropdown-menu', {
          'void-open': handleOpen,
          'void-close': () => setOpen(false),
          'void-select': (e) => run(e.detail.value),
        }),
      ]}
    >
      <void-dropdown-menu-trigger>
        <void-button size="sm" variant="ghost" aria-label="Channel actions" title="Channel actions">
          <svg width="12" height="12" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
            <circle cx="3" cy="8" r="1.5" />
            <circle cx="8" cy="8" r="1.5" />
            <circle cx="13" cy="8" r="1.5" />
          </svg>
        </void-button>
      </void-dropdown-menu-trigger>
      <void-dropdown-menu-content>
        <Show when={open()}>
          <void-dropdown-menu-item value="up" disabled={!props.canMoveUp || undefined}>Move up</void-dropdown-menu-item>
          <void-dropdown-menu-item value="down" disabled={!props.canMoveDown || undefined}>Move down</void-dropdown-menu-item>
          <void-dropdown-menu-item value="reset" disabled={!props.canReset || undefined}>Reset order</void-dropdown-menu-item>
        </Show>
      </void-dropdown-menu-content>
    </void-dropdown-menu>
  );
}
