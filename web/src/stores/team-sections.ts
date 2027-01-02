// SPDX-License-Identifier: Apache-2.0
// Which team sections are open. Shared by every mounted sidebar: the standalone
// page has two, one of them in the phone drawer.
import { createSignal, untrack } from 'solid-js';
import { loadLastChannel } from '../lib/last-channel';
import { parseFlags, patchFlag, readPreferences, watchPreference } from '../lib/preferences';

const loadChosen = (): Map<string, boolean> => parseFlags(readPreferences().openTeamSections);

/** Sections the person opened (true) or closed (false) themselves. */
const [chosen, setChosen] = createSignal(loadChosen());
// Changed here, in another window or on another device.
watchPreference('openTeamSections', (value) => setChosen(parseFlags(value)));
/** Sections opened because a channel in them was. */
const [opened, setOpened] = createSignal<ReadonlySet<string>>(new Set());
let shownChannel: string | undefined;
let shownKey: string | undefined;
/** The channel that was open before this page: showing it again does not reopen a section closed by hand. */
let before = loadLastChannel();

export const isSectionOpen = (key: string): boolean => opened().has(key) || chosen().get(key) === true;

function choose(key: string, open: boolean | undefined): void {
  setChosen((prev) => {
    const next = new Map(prev);
    if (open === undefined) next.delete(key);
    else next.set(key, open);
    return next;
  });
  patchFlag('openTeamSections', key, open);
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
  const reloaded = shownChannel === undefined && before === ref;
  shownChannel = ref;
  shownKey = key;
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
  before = loadLastChannel();
  setChosen(loadChosen());
  setOpened(new Set<string>());
}
