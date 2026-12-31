// SPDX-License-Identifier: Apache-2.0
// What a person's click on a button of an agent's card posts. Mirrors the server's rules (pkg/daemon/card_action.go)
// so the person sees the text before it is posted under their name; the server decides again and never trusts this.
import type { AgentCard } from './agent-card';

interface Component {
  id?: string;
  component?: string;
  child?: string;
  text?: unknown;
  action?: { event?: { name?: string; userMessage?: unknown } };
}

/** The components of the card's createSurface, by ID. */
function components(card: AgentCard): Map<string, Component> {
  const out = new Map<string, Component>();
  for (const m of card.messages) {
    const list = (m as { createSurface?: { components?: Component[] } })?.createSurface?.components;
    for (const c of list ?? []) if (c && typeof c.id === 'string') out.set(c.id, c);
  }
  return out;
}

/** True when the card has a button that sends an event to the agent. */
export function cardHasEvents(card: AgentCard): boolean {
  for (const c of components(card).values()) if (c.action?.event?.name) return true;
  return false;
}

/**
 * True when `s` shows exactly as written when drawn as Markdown. The same rule as the server's `cardTextIsPlain`
 * (pkg/daemon/card_text.go); both are tested with pkg/daemon/testdata/card_text_cases.json.
 */
export function isPlainText(s: string): boolean {
  if (s === '' || /[\\`*_~[\]()<>#|@:&\n\r\t]/.test(s)) return false;
  if (s !== s.replace(/^ +/, '')) return false;
  return !/^(?:[-+=]+|\d+[.)])(?:\s|$)/.test(s) && !/www\./i.test(s);
}

/** The text as posted: line breaks kept, only the ends trimmed. The same as the server's `cleanCardText`. */
export function cleanText(s: string): string {
  return s.replace(/\r\n?/g, '\n').trim();
}

const norm = (s: string): string => s.split(/\s+/).filter(Boolean).join(' ').toLowerCase();

export interface ActionText {
  /** The text that will be posted: the card's fixed text, or the data-model text as resolved in this browser. */
  text: string;
  /** The text is bound to the data model, so it can hold what the person typed. */
  bound: boolean;
  /** The person must see the text first and agree. */
  needsConfirm: boolean;
}

/**
 * The public text of an action. Fixed text that equals the button's visible label is posted at once; fixed text that
 * differs from it ("No" posting "I approve"), the default "chose <name>" when it differs, and text bound to the data
 * model are shown first. A label that is bound or can't be worked out counts as different.
 */
export function actionText(
  card: AgentCard,
  action: { name?: unknown; sourceComponentId?: unknown; userMessage?: unknown },
): ActionText | null {
  const comps = components(card);
  const comp = comps.get(String(action.sourceComponentId ?? ''));
  const ev = comp?.action?.event;
  if (!ev || !ev.name || ev.name !== action.name) return null;
  const labelNode = comp?.child ? comps.get(comp.child) : undefined;
  const label = typeof labelNode?.text === 'string' ? labelNode.text : '';
  if ('userMessage' in ev && typeof ev.userMessage !== 'string') {
    return { text: typeof action.userMessage === 'string' ? action.userMessage : '', bound: true, needsConfirm: true };
  }
  const text = typeof ev.userMessage === 'string' ? ev.userMessage : `chose ${ev.name}`;
  return { text, bound: false, needsConfirm: !isPlainText(label) || !isPlainText(text) || norm(text) !== norm(label) };
}

/** An ID for one click: a retry of it sends the same one, so it counts once. */
export function newClickId(): string {
  const c = globalThis.crypto;
  if (c && typeof c.randomUUID === 'function') return c.randomUUID();
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

/**
 * Who will be able to read what the person typed, as the notice before they act. `readers` are the reply handles
 * saved with the card when it was sent; a card sent before they were saved has none (null), and there only the
 * sender can read it. `lookups` is when the card's lookups send text: on Enter or a button, also while typing, or
 * never (also for a card without any).
 */
export function readersNotice(sender: string, readers: string[] | null, lookups: 'action' | 'live' | 'off' = 'off'): string {
  const names = [sender, ...(readers ?? []).filter((r) => r.toLowerCase() !== sender.toLowerCase())];
  const list = names.map((n) => `@${n}`).join(', ');
  const when = {
    off: 'What you type is sent only when you press a button.',
    action: 'What you type is sent only when you press Enter or a button.',
    live: `Live search is on: what you type in a search field is sent to @${sender} while you type. Other fields are sent only when you press a button.`,
  }[lookups];
  return `${when} It can then be read by ${list} (the agent that sent this card${
    names.length > 1 ? ' and the one that gets its replies' : ''
  }) and you. Only text you agree to post appears in the channel.`;
}

/** The reply handles saved as readers of a card's input (`a2ui_card_readers`), or null for a card sent before. */
export function cardReaders(metadata: unknown): string[] | null {
  const v = (metadata as Record<string, unknown> | undefined)?.a2ui_card_readers;
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : null;
}

/** The people a card is limited to (`a2ui_card_for`), or none. */
export function cardFor(metadata: unknown): string[] {
  const v = (metadata as Record<string, unknown> | undefined)?.a2ui_card_for;
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
}

/** What a reply that came from a card carries (`a2ui_card_action`), or null. */
export function cardActionMark(
  metadata: unknown,
): { messageId: number; seq: number; revision: number; name: string; text: 'fixed' | 'bound' } | null {
  const v = (metadata as Record<string, unknown> | undefined)?.a2ui_card_action as Record<string, unknown> | undefined;
  if (!v || typeof v !== 'object') return null;
  return {
    messageId: Number(v.message_id) || 0,
    seq: Number(v.seq) || 0,
    revision: Number(v.revision) || 1,
    name: typeof v.name === 'string' ? v.name : '',
    // Cards answered before the server said which: the text may have come from the data model.
    text: v.text === 'fixed' ? 'fixed' : 'bound',
  };
}

/** The mark's wording: fixed text was written by the card, bound text may be what the person typed. */
export function cardMarkLabel(text: 'fixed' | 'bound', person: string): string {
  return text === 'fixed'
    ? `written by the card, not typed by ${person}`
    : `text from the card's data: ${person} may have typed it`;
}

/** The reply's text without its `[card #channel#seq, action N]` part, which the mark shows (the body keeps it for CLI and MCP). */
export function stripCardRef(body: string): string {
  return body.replace(/\s*\[card #[^\]\s,]+#\d+, action \d+\]/, '');
}

/** When the card was last updated (`a2ui_card_updated_at`), or null for a card never updated. */
export function cardUpdatedAt(metadata: unknown): string | null {
  const v = (metadata as Record<string, unknown> | undefined)?.a2ui_card_updated_at;
  return typeof v === 'string' && !Number.isNaN(Date.parse(v)) ? v : null;
}

/** True when the agent closed the card (`a2ui_card_closed`): it shows its plain text and refuses actions. */
export function cardClosed(metadata: unknown): boolean {
  return (metadata as Record<string, unknown> | undefined)?.a2ui_card_closed === true;
}

/**
 * Store helper for the `card.updated` push: puts the latest card, its time and whether it is closed into the
 * message's metadata, keeping every other message and everything else of the message (text, reactions, unread)
 * as it is. An older revision than the one held is ignored (a push can arrive after a reload).
 */
export function withCardUpdate<T extends { id?: number; metadata?: Record<string, unknown> }>(
  list: T[],
  ev: { messageId: number; revision: number; updatedAt: string; closed?: boolean; card: Record<string, unknown> },
): T[] {
  const idx = list.findIndex((m) => m.id === ev.messageId);
  if (idx === -1) return list;
  const held = Number((list[idx]!.metadata?.a2ui_card as { revision?: unknown } | undefined)?.revision) || 0;
  if (ev.revision <= held && held > 0) return list;
  const next = list.slice();
  const metadata: Record<string, unknown> = { ...list[idx]!.metadata, a2ui_card: ev.card, a2ui_card_updated_at: ev.updatedAt };
  if (ev.closed) metadata.a2ui_card_closed = true;
  next[idx] = { ...list[idx]!, metadata };
  return next;
}
