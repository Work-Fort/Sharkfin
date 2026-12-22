// SPDX-License-Identifier: Apache-2.0
// What an update of a card does to what a person has typed into it. The agent's update is the new card; what the
// person typed survives it when its data path still exists and the agent did not change that path. Otherwise the
// agent's value wins and the card says so.
import type { AgentCard } from './agent-card';
import { formatDateLabel, formatTime, isSameDay } from './date';

type Json = unknown;

const isObj = (v: Json): v is Record<string, Json> => !!v && typeof v === 'object' && !Array.isArray(v);

/** Every leaf (a value that is not a plain object) of a data model, by JSON pointer. */
export function leaves(model: Json, base = ''): Map<string, Json> {
  const out = new Map<string, Json>();
  const walk = (v: Json, p: string): void => {
    if (isObj(v)) {
      for (const [k, x] of Object.entries(v)) walk(x, `${p}/${k.replace(/~/g, '~0').replace(/\//g, '~1')}`);
    } else out.set(p, v);
  };
  walk(model, base);
  return out;
}

const same = (a: Json, b: Json): boolean => JSON.stringify(a) === JSON.stringify(b);

function setAt(model: Record<string, Json>, pointer: string, value: Json): void {
  const parts = pointer.split('/').slice(1).map((s) => s.replace(/~1/g, '/').replace(/~0/g, '~'));
  let cur = model;
  for (const k of parts.slice(0, -1)) {
    if (!isObj(cur[k])) cur[k] = {};
    cur = cur[k] as Record<string, Json>;
  }
  if (parts.length) cur[parts[parts.length - 1]!] = value;
}

/** The data model the card was created with (`createSurface.dataModel`), or an empty one. */
export function cardDataModel(card: AgentCard): Record<string, Json> {
  const cs = (card.messages[0] as { createSurface?: { dataModel?: Json } } | undefined)?.createSurface;
  return isObj(cs?.dataModel) ? (cs!.dataModel as Record<string, Json>) : {};
}

/** The paths the components of a card bind (`{"@path": "/name"}`), with the label of the field that does. */
export function boundPaths(card: AgentCard): Map<string, string> {
  const out = new Map<string, string>();
  const walk = (v: Json): void => {
    if (Array.isArray(v)) v.forEach(walk);
    else if (isObj(v)) {
      const val = v.value;
      if (isObj(val) && typeof val['@path'] === 'string' && !out.has(val['@path'])) {
        out.set(val['@path'], typeof v.label === 'string' ? v.label : '');
      }
      Object.values(v).forEach(walk);
    }
  };
  walk(card.messages);
  return out;
}

export interface Merged {
  /** The card to show: the new card with the person's text put back where it survives. */
  card: AgentCard;
  /** Fields where what the person typed was replaced by the agent's value, by label (or path). */
  replaced: string[];
}

/**
 * Puts what the person typed (`live`, the data model on screen now) into `next` where it survives. `prev` is the
 * card the person was typing into: a value that differs from its data model is what they typed.
 */
export function keepTypedText(prev: AgentCard, next: AgentCard, live: Json): Merged {
  if (!isObj(live)) return { card: next, replaced: [] };
  const was = leaves(cardDataModel(prev));
  const nowAgent = leaves(cardDataModel(next));
  const bound = boundPaths(next);
  const merged = JSON.parse(JSON.stringify(cardDataModel(next))) as Record<string, Json>;
  const replaced: string[] = [];
  for (const [path, typed] of leaves(live)) {
    if (was.has(path) && same(was.get(path), typed)) continue; // not edited
    if (!was.has(path) && (typed === '' || typed === undefined)) continue;
    const exists = nowAgent.has(path) || bound.has(path);
    const agentChanged = !same(was.get(path), nowAgent.get(path));
    if (exists && !agentChanged) setAt(merged, path, typed);
    else if (!same(typed, nowAgent.get(path))) replaced.push(bound.get(path) || path);
  }
  const m = JSON.parse(JSON.stringify(next.messages)) as Array<{ createSurface?: { dataModel?: Json } }>;
  if (m[0]?.createSurface) {
    if (Object.keys(merged).length) m[0].createSurface.dataModel = merged;
    else delete m[0].createSurface.dataModel;
  }
  return { card: { ...next, messages: m }, replaced };
}

/** The time of an update: the time of day when it was today, else the date and the time ("Yesterday 3:53 PM"). */
export function formatUpdatedAt(iso: string, now: Date = new Date()): string {
  const time = formatTime(iso);
  if (isSameDay(iso, now.toISOString())) return time;
  const day = formatDateLabel(iso, [], now);
  return day ? `${day} ${time}` : time;
}
