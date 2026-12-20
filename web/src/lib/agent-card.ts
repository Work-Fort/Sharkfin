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
}

/** The card of a message, or null when it has none or the stored value is not one. */
export function parseAgentCard(metadata: MessageMetadata | undefined | null): AgentCard | null {
  const raw = metadata?.[AGENT_CARD_KEY] as Partial<AgentCard> | undefined;
  if (!raw || typeof raw !== 'object') return null;
  if (typeof raw.surfaceId !== 'string' || !Array.isArray(raw.messages) || raw.messages.length !== 1) return null;
  const m = raw.messages[0] as { version?: unknown; createSurface?: unknown } | null;
  if (!m || m.version !== '1.0' || !m.createSurface || typeof m.createSurface !== 'object') return null;
  return { surfaceId: raw.surfaceId, messages: raw.messages };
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
