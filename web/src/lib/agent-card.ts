// SPDX-License-Identifier: Apache-2.0
// A card an agent sent with `sharkfin send --a2ui`: stored by the server under `a2ui_card`, apart from the
// `a2ui` / `a2ui_prompt` keys of Sharkfin's own question cards, so it can never pose as a question.
import type { MessageMetadata } from '@workfort/sharkfin-client';

export const AGENT_CARD_KEY = 'a2ui_card';
/** How a card names a file sent with its message; the server stores the attachment ID after it. */
export const AGENT_CARD_ATTACHMENT_SCHEME = 'attachment:';

export interface AgentCard {
  surfaceId: string;
  /** The one v1.0 createSurface message. */
  messages: unknown[];
  /** Which revision of the card this is (1 for a card sent before revisions). */
  revision: number;
}

/** The card of a message, or null when it has none or the stored value is not one. */
export function parseAgentCard(metadata: MessageMetadata | undefined | null): AgentCard | null {
  const raw = metadata?.[AGENT_CARD_KEY] as Partial<AgentCard> | undefined;
  if (!raw || typeof raw !== 'object') return null;
  if (typeof raw.surfaceId !== 'string' || !Array.isArray(raw.messages) || raw.messages.length !== 1) return null;
  const m = raw.messages[0] as { version?: unknown; createSurface?: unknown } | null;
  if (!m || m.version !== '1.0' || !m.createSurface || typeof m.createSurface !== 'object') return null;
  // A card stored before the server refused it, or one that bypassed the server: never drawn, so the link
  // prompt can't appear without a click.
  if (opensWithoutClick(raw.messages)) return null;
  const revision = Number((raw as { revision?: unknown }).revision);
  return { surfaceId: raw.surfaceId, messages: raw.messages, revision: Number.isInteger(revision) && revision >= 1 ? revision : 1 };
}

/**
 * True when a card calls openUrl anywhere but as a Button's `action.functionCall`. Only a click may open the
 * link prompt, so a card that calls it as a value (a Text, a label, a check) is not shown.
 */
export function opensWithoutClick(messages: unknown[]): boolean {
  let bad = false;
  const walk = (v: unknown, allowed: unknown): void => {
    if (bad) return;
    if (Array.isArray(v)) {
      for (const x of v) walk(x, null);
    } else if (v && typeof v === 'object') {
      const o = v as Record<string, unknown>;
      if (o['@call'] === 'openUrl' && v !== allowed) {
        bad = true;
        return;
      }
      const isButton = o.component === 'Button';
      const action = isButton && o.action && typeof o.action === 'object' ? (o.action as Record<string, unknown>) : null;
      const fc = action?.functionCall;
      for (const [k, x] of Object.entries(o)) {
        if (k === 'action' && action) {
          // The call itself is allowed; what is inside its arguments is not.
          for (const [ak, ax] of Object.entries(action)) walk(ax, ak === 'functionCall' ? fc : null);
        } else walk(x, null);
      }
    }
  };
  walk(messages, null);
  return bad;
}

/** IDs of the attachments a card shows (`attachment:<id>`), so the message does not list them twice. */
export function agentCardMediaIds(card: AgentCard | null): Set<string> {
  const ids = new Set<string>();
  if (!card) return ids;
  const walk = (v: unknown): void => {
    if (typeof v === 'string') {
      if (v.startsWith(AGENT_CARD_ATTACHMENT_SCHEME)) ids.add(v.slice(AGENT_CARD_ATTACHMENT_SCHEME.length));
    } else if (Array.isArray(v)) v.forEach(walk);
    else if (v && typeof v === 'object') Object.values(v).forEach(walk);
  };
  walk(card.messages);
  return ids;
}

/** The address when it is an absolute https or http one, otherwise null. Anything else never opens. */
export function safeLinkUrl(value: unknown): string | null {
  if (typeof value !== 'string') return null;
  try {
    const u = new URL(value);
    return (u.protocol === 'https:' || u.protocol === 'http:') && u.host ? u.href : null;
  } catch {
    return null;
  }
}
