// SPDX-License-Identifier: Apache-2.0
import type { Channel } from '@workfort/sharkfin-client';

export interface ChannelTreeNode {
  channel: Channel;
  children: Channel[];
  autoExpand: boolean;
}

const COLLAPSED_STORAGE_KEY = 'sharkfin:collapsed-parents';

/** Returns the concise sub-channel display label when a channel belongs to a parent. */
export function channelShortName(ch: Channel): string {
  if (ch.displayName) return ch.displayName;
  if (ch.parentName && ch.name.startsWith(`${ch.parentName}-`) && ch.name.length > ch.parentName.length + 1) {
    return ch.name.slice(ch.parentName.length + 1);
  }
  return ch.name;
}

/**
 * What people see as the channel's name: a top-level channel's display name when it has one,
 * otherwise the full name. The name stays the address, in links and `#channel#seq` references.
 */
export function channelLabel(ch: Channel): string {
  return !ch.parentName && ch.displayName ? ch.displayName : ch.name;
}

/** The label of the channel with this name, or the name when it is not listed. */
export function channelLabelOf(channels: readonly Channel[], name: string): string {
  const ch = channels.find((c) => c.name === name);
  return ch ? channelLabel(ch) : name;
}

/** The label, with the name after it when that is something else. */
export function channelLabelWithName(ch: Channel): string {
  const label = channelLabel(ch);
  return label === ch.name ? `#${ch.name}` : `#${label} (#${ch.name})`;
}

/** True when a lowercase search term is part of the channel's name or display name. */
export function channelMatches(ch: Channel, term: string): boolean {
  return ch.name.toLowerCase().includes(term) || channelShortName(ch).toLowerCase().includes(term);
}

/**
 * Organizes channels into a 2-tier tree (top-level parents + depth-2 children).
 * Orphaned children (whose parent isn't visible) are promoted to top-level.
 */
export function buildChannelTree(channels: Channel[], searchTerm = ''): ChannelTreeNode[] {
  const term = searchTerm.trim().toLowerCase();
  const byName = new Map<string, Channel>();
  for (const ch of channels) {
    byName.set(ch.name, ch);
  }

  const childrenByParent = new Map<string, Channel[]>();
  const topLevel: Channel[] = [];

  for (const ch of channels) {
    if (ch.parentName && byName.has(ch.parentName)) {
      const list = childrenByParent.get(ch.parentName) ?? [];
      list.push(ch);
      childrenByParent.set(ch.parentName, list);
    } else {
      topLevel.push(ch);
    }
  }

  const nodes: ChannelTreeNode[] = [];
  for (const parent of topLevel) {
    const allChildren = childrenByParent.get(parent.name) ?? [];
    if (!term) {
      nodes.push({ channel: parent, children: allChildren, autoExpand: false });
      continue;
    }

    const parentMatches = channelMatches(parent, term);
    const matchingChildren = allChildren.filter((c) => channelMatches(c, term));
    if (parentMatches) {
      nodes.push({
        channel: parent,
        children: matchingChildren.length > 0 ? matchingChildren : allChildren,
        autoExpand: matchingChildren.length > 0,
      });
    } else if (matchingChildren.length > 0) {
      nodes.push({ channel: parent, children: matchingChildren, autoExpand: true });
    }
  }

  return nodes;
}

/** Loads persisted collapsed parent channel names from localStorage safely. */
export function loadCollapsedParents(): Set<string> {
  try {
    if (typeof localStorage === 'undefined' || typeof localStorage.getItem !== 'function') {
      return new Set();
    }
    const raw = localStorage.getItem(COLLAPSED_STORAGE_KEY);
    if (!raw) return new Set();
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return new Set();
    return new Set(parsed.filter((v): v is string => typeof v === 'string'));
  } catch {
    return new Set();
  }
}

/** Persists collapsed parent channel names to localStorage safely. */
export function saveCollapsedParents(names: ReadonlySet<string>): void {
  try {
    if (typeof localStorage === 'undefined' || typeof localStorage.setItem !== 'function') {
      return;
    }
    localStorage.setItem(COLLAPSED_STORAGE_KEY, JSON.stringify(Array.from(names)));
  } catch {
    // Ignore storage quota / SSR failures.
  }
}
