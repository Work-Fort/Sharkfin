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
  return { text, bound: false, needsConfirm: label === '' || norm(text) !== norm(label) };
}

/** An ID for one click: a retry of it sends the same one, so it counts once. */
export function newClickId(): string {
  const c = globalThis.crypto;
  if (c && typeof c.randomUUID === 'function') return c.randomUUID();
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

/** Who will be able to read what the person typed, as the notice before they act. */
export function readersNotice(sender: string, replyTo: string[]): string {
  const names = [sender, ...replyTo.filter((r) => r.toLowerCase() !== sender.toLowerCase())];
  const list = names.map((n) => `@${n}`).join(', ');
  return `What you type is sent only when you press a button. It can then be read by ${list} (the agent that sent this card${
    names.length > 1 ? ' and the one that gets its replies' : ''
  }) and you; it is not in the channel.`;
}

/** The people a card is limited to (`a2ui_card_for`), or none. */
export function cardFor(metadata: unknown): string[] {
  const v = (metadata as Record<string, unknown> | undefined)?.a2ui_card_for;
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
}

/** What a reply that came from a card carries (`a2ui_card_action`), or null. */
export function cardActionMark(metadata: unknown): { messageId: number; seq: number; revision: number; name: string } | null {
  const v = (metadata as Record<string, unknown> | undefined)?.a2ui_card_action as Record<string, unknown> | undefined;
  if (!v || typeof v !== 'object') return null;
  return {
    messageId: Number(v.message_id) || 0,
    seq: Number(v.seq) || 0,
    revision: Number(v.revision) || 1,
    name: typeof v.name === 'string' ? v.name : '',
  };
}
