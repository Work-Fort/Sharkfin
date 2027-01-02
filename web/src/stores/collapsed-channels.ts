// SPDX-License-Identifier: Apache-2.0
// Which channels have their sub-channels folded away. Shared by every mounted sidebar.
import { createSignal } from 'solid-js';
import type { Channel } from '@workfort/sharkfin-client';
import { parseFlags, patchFlag, readPreferences, watchPreference } from '../lib/preferences';

const parse = (value: unknown): ReadonlySet<string> =>
  new Set([...parseFlags(value)].filter(([, folded]) => folded).map(([ref]) => ref));

/** As of the last change: a read of the signal lags it until the next flush. */
let now = parse(readPreferences().collapsedChannels);
const [collapsed, setCollapsed] = createSignal(now);
function show(next: ReadonlySet<string>): void {
  now = next;
  setCollapsed(next);
}
// Changed here, in another window or on another device.
watchPreference('collapsedChannels', (value) => show(parse(value)));

const refOf = (ch: Channel): string => ch.uuid || ch.name;

export const isCollapsed = (ch: Channel): boolean => collapsed().has(refOf(ch));

/** Folds the sub-channels of a channel away, or shows them again. */
export function toggleCollapsed(ch: Channel): void {
  const ref = refOf(ch);
  const next = new Set(now);
  const shown = next.delete(ref);
  if (!shown) next.add(ref);
  show(next);
  patchFlag('collapsedChannels', ref, shown ? undefined : true);
}
