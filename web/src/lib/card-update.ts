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

const FIELD_TYPES = new Set(['TextField', 'CheckBox', 'Slider', 'DateTimeInput']);

/**
 * The fields of a card in the order they are drawn: [{ id, type }], or null when that order isn't certain
 * (a list built from a template, tabs or a modal, a component used twice, a component that is missing).
 * The surface has no component IDs in its DOM, so the field the person was in is found by its place in this order.
 */
export function fieldOrder(card: { messages: unknown[] }): Array<{ id: string; type: string }> | null {
  const cs = (card.messages[0] as { createSurface?: { components?: unknown } } | undefined)?.createSurface;
  const list = cs?.components;
  if (!Array.isArray(list)) return null;
  const byId = new Map<string, Record<string, unknown>>();
  for (const c of list) {
    const m = c as Record<string, unknown>;
    if (!m || typeof m.id !== 'string' || byId.has(m.id)) return null;
    byId.set(m.id, m);
  }
  const out: Array<{ id: string; type: string }> = [];
  const seen = new Set<string>();
  let certain = true;
  const visit = (id: string): void => {
    const c = byId.get(id);
    if (!c || seen.has(id)) {
      certain = false; // missing, or drawn twice
      return;
    }
    seen.add(id);
    const type = String(c.component);
    if (FIELD_TYPES.has(type)) out.push({ id, type });
    switch (type) {
      case 'Card':
        if (typeof c.child === 'string') visit(c.child);
        break;
      case 'Button':
        break; // its child is a label; a button is not a field
      case 'Row':
      case 'Column': {
        const ch = c.children;
        if (Array.isArray(ch)) ch.forEach((x) => typeof x === 'string' && visit(x));
        else if (ch !== undefined) certain = false; // a template
        break;
      }
      case 'TextField':
      case 'CheckBox':
      case 'Slider':
      case 'DateTimeInput':
      case 'Text':
      case 'Image':
      case 'Video':
      case 'AudioPlayer':
      case 'Icon':
      case 'Divider':
        break;
      default:
        certain = false; // List, Tabs, Modal, ChoicePicker: the drawn order isn't known here
    }
  };
  visit('root');
  return certain ? out : null;
}
