// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { SharkfinError } from '@workfort/sharkfin-client';
import type { AgentCard } from '../../src/lib/agent-card';
import { agentFunctions, cardHasLookups, failedLookup, lookupNotice } from '../../src/lib/card-lookup';

const OWN = 'https://agents.example.com/orders.json';
const call = (args: object, catalogId: string | undefined = OWN) => ({ '@call': 'find', catalogId, args });
const card = (...components: object[]): AgentCard => ({
  surfaceId: 'main',
  revision: 1,
  messages: [{ version: '1.0', createSurface: { surfaceId: 'main', components } }],
});
const reads = { q: { '@path': '/q' } };

describe('cardHasLookups', () => {
  it.each<[string, boolean, AgentCard]>([
    ['a binding that reads the data', true, card({ id: 'root', component: 'Text', text: call(reads) })],
    ['one inside a basic function', true, card({ id: 'root', component: 'Text', text: { '@call': 'length', args: { value: call(reads) } } })],
    ['a check', true, card({ id: 'root', component: 'TextField', checks: [{ condition: call(reads) }] })],
    ['a button that calls by itself', false, card({ id: 'root', component: 'Button', action: { functionCall: call(reads) } })],
    ['a binding that reads nothing', false, card({ id: 'root', component: 'Text', text: call({ q: 'Ada' }) })],
    ['a basic function', false, card({ id: 'root', component: 'Text', text: { '@call': 'length', args: reads } })],
    ['a basic function with its catalog', false, card({ id: 'root', component: 'Text', text: call(reads, 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json') })],
    ['plain text', false, card({ id: 'root', component: 'Text', text: 'hello' })],
  ])('%s: %s', (_name, expected, c) => {
    expect(cardHasLookups(c)).toBe(expected);
  });
});

it('finds the functions of the agent that a card calls, also in buttons', () => {
  const other = 'https://agents.example.com/other.json';
  expect(agentFunctions(card(
    { id: 'root', component: 'Text', text: call(reads) },
    { id: 'b', component: 'Button', action: { functionCall: call(reads, other) } },
    { id: 'c', component: 'Text', text: call(reads, 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json') },
    { id: 'd', component: 'Text', text: { ...call(reads), '@call': 'count' } },
  ))).toEqual(new Map([[OWN, new Set(['find', 'count'])], [other, new Set(['find'])]]));
});

describe('a lookup without a value', () => {
  const answered = (error: { code: string; message: string }) => ({ version: '1.0' as const, agentFunctionResponse: { functionCallId: 'f', error } });

  it('says that the agent is offline or was too slow, and leaves other errors to the card', () => {
    expect(lookupNotice(answered({ code: 'AGENT_OFFLINE', message: '' }))).toBe('Agent is offline. You can try again later or keep editing.');
    expect(lookupNotice(answered({ code: 'TIMEOUT', message: '' }))).toBe("Agent didn't respond in time. You can try again or keep editing.");
    expect(lookupNotice(answered({ code: 'NOT_FOUND', message: 'x' }))).toBeNull();
    expect(lookupNotice({ version: '1.0', agentFunctionResponse: { functionCallId: 'f', value: null } })).toBeNull();
  });

  it('ends the call when the server refused it or the connection was lost', () => {
    expect(failedLookup('f', new Error('client: disconnected')).agentFunctionResponse).toMatchObject({ functionCallId: 'f', error: { code: 'TIMEOUT' } });
    expect(failedLookup('f', new SharkfinError('too many calls')).agentFunctionResponse).toMatchObject({ functionCallId: 'f', error: { code: 'EXECUTION_ERROR' } });
  });
});
