// SPDX-License-Identifier: Apache-2.0
// Which team sections are open. Shared by every mounted sidebar: the standalone
// page has two, one of them in the phone drawer.
import { createSignal, untrack } from 'solid-js';

const OPEN_KEY = 'sharkfin:team-sections';
/** The channel whose section was opened last in this tab, so a reload does not reopen a section closed by hand. */
const SHOWN_KEY = 'sharkfin:team-section-channel';

function read(storage: () => Storage, key: string): unknown {
  try {
    return JSON.parse(storage().getItem(key) ?? 'null');
  } catch {
    return null;
  }
}

function write(storage: () => Storage, key: string, value: unknown): void {
  try {
    storage().setItem(key, JSON.stringify(value));
  } catch {
    // Without storage the choice lasts until the page is closed.
  }
}

const local = () => localStorage;
const session = () => sessionStorage;

function loadChosen(): Map<string, boolean> {
  const saved = read(local, OPEN_KEY);
  if (!saved || typeof saved !== 'object' || Array.isArray(saved)) return new Map();
  return new Map(Object.entries(saved).filter((e): e is [string, boolean] => typeof e[1] === 'boolean'));
}

/** Sections the person opened (true) or closed (false) themselves. */
const [chosen, setChosen] = createSignal(loadChosen());
/** Sections opened because a channel in them was. */
const [opened, setOpened] = createSignal<ReadonlySet<string>>(new Set());
let shownChannel: string | undefined;
let shownKey: string | undefined;

export const isSectionOpen = (key: string): boolean => opened().has(key) || chosen().get(key) === true;

function choose(key: string, open: boolean | undefined): void {
  setChosen((prev) => {
    const next = new Map(prev);
    if (open === undefined) next.delete(key);
    else next.set(key, open);
    write(local, OPEN_KEY, Object.fromEntries(next));
    return next;
  });
}

/** Opens or closes a section and remembers it. */
export function setSectionOpen(key: string, open: boolean): void {
  if (!open) {
    setOpened((prev) => {
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  }
  choose(key, open);
}

/** Opens the section of a channel that became the current one, or of the current one when it went to another team. `ref` is the channel's UUID, or its name. */
export function showSectionOf(ref: string, key: string): void {
  if (ref === shownChannel && key === shownKey) return;
  const reloaded = shownChannel === undefined && read(session, SHOWN_KEY) === ref;
  shownChannel = ref;
  shownKey = key;
  write(session, SHOWN_KEY, ref);
  const closedByHand = untrack(chosen).get(key) === false;
  if (!(reloaded && closedByHand)) {
    setOpened((prev) => new Set(prev).add(key));
    if (closedByHand) choose(key, undefined);
  }
}

/** Starts over from what is stored, as a page load does. */
export function resetTeamSections(): void {
  shownChannel = undefined;
  shownKey = undefined;
  setChosen(loadChosen());
  setOpened(new Set<string>());
}
