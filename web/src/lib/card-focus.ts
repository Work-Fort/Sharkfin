// SPDX-License-Identifier: Apache-2.0
// Keeping the focus in the field a person is in when an agent's update draws the card as a new surface. The field is
// named by the component ID and data path the surface puts on every component (`data-a2ui-id`, `data-a2ui-path`),
// which are the same in the new surface. Where it isn't certain that it is the same field, the focus is not put
// back: typing into the wrong field is worse than losing the focus.
import type { AgentCard } from './agent-card';
import { cardDataModel } from './card-update';

/** The components a person enters something into. */
const FIELD_TYPES = new Set(['TextField', 'CheckBox', 'Slider', 'DateTimeInput', 'ChoicePicker']);
/** What can have the focus inside a field. */
const CONTROLS = 'input, textarea, select, button, [tabindex]';
/** The options of a ChoicePicker, each with a focus of its own. */
const OPTIONS = 'void-radio, void-checkbox, void-toggle';

export interface CardFocus {
  id: string;
  path: string;
  type: string;
  /** The option of a ChoicePicker that had the focus. */
  option: string | null;
  /** The place of the control among those of the field (or option), and how many there are. */
  at: number;
  of: number;
  /** The cursor or selection of a text field. */
  start: number | null;
  end: number | null;
}

/** The element that has the focus, inside any shadow roots; null for none. */
export function deepActive(): HTMLElement | null {
  let a: Element | null = document.activeElement;
  while (a?.shadowRoot?.activeElement) a = a.shadowRoot.activeElement;
  return a instanceof HTMLElement && a !== document.body ? a : null;
}

/** The type of the card's component with this ID, or null when there isn't exactly one. */
export function componentType(card: AgentCard, id: string): string | null {
  const cs = (card.messages[0] as { createSurface?: { components?: unknown } } | undefined)?.createSurface;
  if (!Array.isArray(cs?.components)) return null;
  const found = (cs.components as Array<{ id?: unknown; component?: unknown } | null>).filter((c) => c?.id === id);
  return found.length === 1 && typeof found[0]!.component === 'string' ? found[0]!.component : null;
}

/**
 * Whether `path` is the same place in both cards. A copy in a list is named by its position, so it is only certainly
 * the same one when the agent left the whole list as it was.
 */
export function samePlace(prev: AgentCard, next: AgentCard, path: string): boolean {
  if (path === '/') return true;
  let was: unknown = cardDataModel(prev);
  let now: unknown = cardDataModel(next);
  for (const part of path.split('/').slice(1)) {
    if (Array.isArray(was) || Array.isArray(now)) break;
    const key = part.replace(/~1/g, '/').replace(/~0/g, '~');
    was = (was as Record<string, unknown> | null | undefined)?.[key];
    now = (now as Record<string, unknown> | null | undefined)?.[key];
  }
  return was !== undefined && JSON.stringify(was) === JSON.stringify(now);
}

/** The one component drawn with this ID at this path; null when there is none or more than one. */
function drawn(surface: HTMLElement, id: string, path: string): HTMLElement | null {
  const found = [...surface.querySelectorAll<HTMLElement>('[data-a2ui-id]')].filter(
    (el) => el.dataset.a2uiId === id && el.dataset.a2uiPath === path,
  );
  return found.length === 1 ? found[0]! : null;
}

/** Everything in `scope` (itself included) that can have the focus, through shadow roots. */
function controls(scope: HTMLElement): HTMLElement[] {
  const out: HTMLElement[] = scope.matches(CONTROLS) ? [scope] : [];
  const walk = (node: ParentNode): void => {
    for (const el of node.querySelectorAll<HTMLElement>('*')) {
      if (el.matches(CONTROLS)) out.push(el);
      if (el.shadowRoot) walk(el.shadowRoot);
    }
  };
  if (scope.shadowRoot) walk(scope.shadowRoot);
  walk(scope);
  return out;
}

/** An option by its value; a chip by its text, because its value is only its position. */
const optionKey = (el: Element): string =>
  el.matches('void-toggle') ? `text:${el.textContent?.trim() ?? ''}` : `value:${el.getAttribute('value') ?? ''}`;

/** The option `key` of a field, the field itself without one, or null when that isn't exactly one element. */
function scopeOf(field: HTMLElement, key: string | null): HTMLElement | null {
  if (key === null) return field;
  const found = [...field.querySelectorAll<HTMLElement>(OPTIONS)].filter((o) => optionKey(o) === key);
  return found.length === 1 ? found[0]! : null;
}

/** The field of `surface` (showing `card`) that has the focus, or null when there is none or it isn't certain. */
export function captureFocus(surface: HTMLElement, card: AgentCard): CardFocus | null {
  const active = deepActive();
  let light: Element | null = active;
  while (light && !surface.contains(light)) {
    const root = light.getRootNode();
    light = root instanceof ShadowRoot ? root.host : null;
  }
  const field = light?.closest<HTMLElement>('[data-a2ui-id]');
  if (!active || !light || !field || !surface.contains(field)) return null;
  const id = field.dataset.a2uiId!;
  const path = field.dataset.a2uiPath ?? '/';
  const type = componentType(card, id);
  if (!type || !FIELD_TYPES.has(type) || drawn(surface, id, path) !== field) return null;
  const option = light.closest(OPTIONS);
  const key = option && field.contains(option) ? optionKey(option) : null;
  const scope = scopeOf(field, key);
  if (!scope) return null;
  const all = controls(scope);
  const at = all.indexOf(active);
  if (at < 0) return null;
  const { selectionStart, selectionEnd } = active as HTMLInputElement;
  return { id, path, type, option: key, at, of: all.length, start: selectionStart ?? null, end: selectionEnd ?? null };
}

type Opened = HTMLElement & { updateComplete?: Promise<unknown> };

/** Shows the tabs and opens the modals the field is in, as they were when the person was in it. */
async function reveal(surface: HTMLElement, field: HTMLElement): Promise<void> {
  const changed: Opened[] = [];
  for (let el: HTMLElement | null = field; el && el !== surface; el = el.parentElement) {
    if (el.localName === 'void-tabs-content') {
      const tabs = el.closest('void-tabs') as (Opened & { value: string }) | null;
      const value = el.getAttribute('value');
      if (tabs && value !== null && tabs.value !== value) {
        tabs.value = value;
        changed.push(tabs);
      }
    } else if (el.localName === 'void-dialog' && !(el as Opened & { open: boolean }).open) {
      (el as Opened & { open: boolean }).open = true;
      changed.push(el);
    }
  }
  await Promise.all(changed.map((el) => el.updateComplete));
}

/**
 * Puts the focus back into the field `want` of the new `surface`. `prev` and `next` are the agent's cards before and
 * after the update. Stops when `current` says the surface was replaced, or when the person moved the focus elsewhere.
 */
export async function restoreFocus(
  surface: HTMLElement,
  want: CardFocus,
  prev: AgentCard,
  next: AgentCard,
  current: () => boolean,
): Promise<void> {
  if (componentType(next, want.id) !== want.type || !samePlace(prev, next, want.path)) return;
  let shown = false;
  for (let tries = 0; tries < 20 && current(); tries++) {
    const elsewhere = deepActive();
    if (elsewhere && !surface.contains(elsewhere)) return;
    const field = drawn(surface, want.id, want.path);
    const scope = field && scopeOf(field, want.option);
    const all = scope ? controls(scope) : [];
    if (field && all.length === want.of) {
      if (!shown) {
        shown = true;
        await reveal(surface, field);
        if (!current()) return;
      }
      const target = all[want.at]!;
      target.focus();
      if (deepActive() === target) {
        if (want.start !== null && want.end !== null) {
          try {
            (target as HTMLInputElement).setSelectionRange(want.start, want.end);
          } catch {
            /* not a text input */
          }
        }
        return;
      }
    }
    await new Promise((resolve) => requestAnimationFrame(resolve));
  }
}
