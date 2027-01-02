// SPDX-License-Identifier: Apache-2.0
import { createSignal, Show } from 'solid-js';
import { iconOnly } from '../lib/button-state';
import { stopNativeClick } from '../lib/stop-click';
import { voidEvents } from '../lib/void-events';

/** Sorts a sub-channel without dragging. */
interface RowOrder {
  canMoveUp: boolean;
  canMoveDown: boolean;
  canReset: boolean;
  onMoveUp: () => void;
  onMoveDown: () => void;
  onReset: () => void;
}

interface RowMenuProps {
  label: string;
  order?: RowOrder;
  /** With a touch screen the row's other buttons are in here too: there is room for one that a finger can hit. */
  star?: { starred: boolean; onToggle: (starred: boolean) => void };
  onNewSubChannel?: () => void;
}

/** The menu in the row of a channel or DM. */
export function RowMenu(props: RowMenuProps) {
  // The items are only rendered while open: a long list has one of these in every sub-channel's row.
  const [open, setOpen] = createSignal(false);
  let menuEl: HTMLElement | undefined;

  const handleOpen = () => {
    setOpen(true);
    // There was no item to focus yet when it opened.
    requestAnimationFrame(() => menuEl?.querySelector<HTMLElement>('void-dropdown-menu-item:not([disabled])')?.focus());
  };
  const run = (action: string) => {
    if (action === 'up') props.order?.onMoveUp();
    else if (action === 'down') props.order?.onMoveDown();
    else if (action === 'reset') props.order?.onReset();
    else if (action === 'star') props.star?.onToggle(!props.star.starred);
    else if (action === 'new') return props.onNewSubChannel?.();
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
        <void-button size="sm" variant="ghost" ref={iconOnly} aria-label={props.label} title={props.label}>
          <svg width="12" height="12" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
            <circle cx="3" cy="8" r="1.5" />
            <circle cx="8" cy="8" r="1.5" />
            <circle cx="13" cy="8" r="1.5" />
          </svg>
        </void-button>
      </void-dropdown-menu-trigger>
      <void-dropdown-menu-content>
        <Show when={open()}>
          <Show when={props.star}>
            {(star) => <void-dropdown-menu-item value="star">{star().starred ? 'Unstar' : 'Star'}</void-dropdown-menu-item>}
          </Show>
          <Show when={props.onNewSubChannel}>
            <void-dropdown-menu-item value="new">New sub-channel</void-dropdown-menu-item>
          </Show>
          <Show when={props.order}>
            {(order) => (
              <>
                <void-dropdown-menu-item value="up" disabled={!order().canMoveUp || undefined}>Move up</void-dropdown-menu-item>
                <void-dropdown-menu-item value="down" disabled={!order().canMoveDown || undefined}>Move down</void-dropdown-menu-item>
                <void-dropdown-menu-item value="reset" disabled={!order().canReset || undefined}>Reset order</void-dropdown-menu-item>
              </>
            )}
          </Show>
        </Show>
      </void-dropdown-menu-content>
    </void-dropdown-menu>
  );
}
