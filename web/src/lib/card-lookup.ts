// SPDX-License-Identifier: Apache-2.0
// Lookups: an open card asks the agent that sent it for a value (A2UI `callAgentFunction`), without being submitted.
import { SharkfinError, type AgentFunctionResponseMessage } from '@workfort/sharkfin-client';
import type { AgentCard } from './agent-card';

export const LOOKUP_TIMEOUT_TEXT = "Agent didn't respond in time. You can try again or keep editing.";
export const LOOKUP_OFFLINE_TEXT = 'Agent is offline. You can try again later or keep editing.';

/** Catalogs of the specification: their functions run in the renderer. */
const SPEC_CATALOGS = 'https://a2ui.org/';

/** The components of the card's createSurface. */
const components = (card: AgentCard): unknown[] =>
  card.messages.map((m) => (m as { createSurface?: { components?: unknown } } | null)?.createSurface?.components);

/** The functions of the agent that the card calls, also in buttons, by the catalog the calls name. */
export function agentFunctions(card: AgentCard): Map<string, Set<string>> {
  const found = new Map<string, Set<string>>();
  const walk = (v: unknown): void => {
    if (Array.isArray(v)) return v.forEach(walk);
    if (!v || typeof v !== 'object') return;
    const o = v as Record<string, unknown>;
    if (typeof o['@call'] === 'string' && typeof o.catalogId === 'string' && !o.catalogId.startsWith(SPEC_CATALOGS)) {
      found.set(o.catalogId, (found.get(o.catalogId) ?? new Set()).add(o['@call']));
    }
    Object.values(o).forEach(walk);
  };
  walk(components(card));
  return found;
}

/**
 * True when typing in the card can ask its agent something: a call of an agent function in a binding that reads the
 * card's data. The call a button makes itself is not one: it is sent when the button is pressed.
 */
export function cardHasLookups(card: AgentCard): boolean {
  const walk = (v: unknown): boolean => {
    if (Array.isArray(v)) return v.some(walk);
    if (!v || typeof v !== 'object') return false;
    const o = v as Record<string, unknown>;
    if (typeof o['@call'] === 'string' && typeof o.catalogId === 'string' && !o.catalogId.startsWith(SPEC_CATALOGS)) {
      return JSON.stringify(o.args ?? {}).includes('"@path":');
    }
    return Object.entries(o).some(([k, x]) => !(k === 'action' && o.component === 'Button') && walk(x));
  };
  return walk(components(card));
}

/** The response that ends a call the server gave no response for, so that the card stops waiting. */
export function failedLookup(functionCallId: string, e: unknown): AgentFunctionResponseMessage {
  const refused = e instanceof SharkfinError;
  return {
    version: '1.0',
    agentFunctionResponse: {
      functionCallId,
      error: refused ? { code: 'EXECUTION_ERROR', message: e.serverMessage } : { code: 'TIMEOUT', message: 'No answer from the server.' },
    },
  };
}

/** What to tell the person about a response; null when there is nothing to add to what the card itself shows. */
export function lookupNotice(response: AgentFunctionResponseMessage): string | null {
  switch (response.agentFunctionResponse.error?.code) {
    case 'TIMEOUT':
      return LOOKUP_TIMEOUT_TEXT;
    case 'AGENT_OFFLINE':
      return LOOKUP_OFFLINE_TEXT;
    default:
      return null;
  }
}
