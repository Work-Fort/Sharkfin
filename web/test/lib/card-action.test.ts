// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { AgentCard } from '../../src/lib/agent-card';
import { actionText, cardActionMark, cardFor, cardHasEvents, newClickId, readersNotice } from '../../src/lib/card-action';

const button = (id: string, label: string, event: object) => [
  { id, component: 'Button', child: `${id}_t`, action: { event } },
  { id: `${id}_t`, component: 'Text', text: label },
];
const card = (...comps: object[]): AgentCard => ({
  surfaceId: 'main',
  revision: 1,
  messages: [{ version: '1.0', createSurface: { surfaceId: 'main', components: comps.flat() } }],
});

describe('actionText', () => {
  const c = card(
    ...button('ok', 'Approve', { name: 'approve', userMessage: 'Approve' }),
    ...button('no', 'No', { name: 'decline', userMessage: 'I approve' }),
    ...button('bound', 'Send', { name: 'say', userMessage: { '@path': '/note' } }),
    ...button('plain', 'Go', { name: 'go' }),
    ...button('same', 'go', { name: 'go' }),
  );
  it('posts at once fixed text that equals the label', () => {
    expect(actionText(c, { name: 'approve', sourceComponentId: 'ok' })).toEqual({ text: 'Approve', bound: false, needsConfirm: false });
  });
  it('shows first fixed text that differs from the label', () => {
    expect(actionText(c, { name: 'decline', sourceComponentId: 'no' })).toEqual({ text: 'I approve', bound: false, needsConfirm: true });
  });
  it('shows first text bound to the data model, as resolved here', () => {
    expect(actionText(c, { name: 'say', sourceComponentId: 'bound', userMessage: 'hello' })).toEqual({ text: 'hello', bound: true, needsConfirm: true });
  });
  it('uses "chose <name>" without userMessage, and shows it first unless it is the label', () => {
    expect(actionText(c, { name: 'go', sourceComponentId: 'plain' })).toEqual({ text: 'chose go', bound: false, needsConfirm: true });
  });
  it('knows nothing of a button the card does not have', () => {
    expect(actionText(c, { name: 'approve', sourceComponentId: 'nope' })).toBeNull();
    expect(actionText(c, { name: 'other', sourceComponentId: 'ok' })).toBeNull();
  });
  it('treats a label it cannot work out as different', () => {
    const odd = card({ id: 'b', component: 'Button', child: 't', action: { event: { name: 'x', userMessage: 'x' } } }, { id: 't', component: 'Text', text: { '@path': '/l' } });
    expect(actionText(odd, { name: 'x', sourceComponentId: 'b' })?.needsConfirm).toBe(true);
  });
  it('finds events', () => {
    expect(cardHasEvents(c)).toBe(true);
    expect(cardHasEvents(card({ id: 'root', component: 'Text', text: 'x' }))).toBe(false);
  });
});

describe('helpers', () => {
  it('makes a click ID per click', () => {
    expect(newClickId()).not.toBe(newClickId());
  });
  it('says who can read the input', () => {
    expect(readersNotice('worker', [])).toContain('@worker');
    expect(readersNotice('worker', ['lead'])).toContain('@worker, @lead');
    expect(readersNotice('worker', ['Worker'])).not.toContain('@worker, @Worker');
  });
  it('reads the for list and the card mark', () => {
    expect(cardFor({ a2ui_card_for: ['kazw', 3] })).toEqual(['kazw']);
    expect(cardFor(undefined)).toEqual([]);
    expect(cardActionMark({ a2ui_card_action: { message_id: 4, seq: 9, revision: 2, name: 'go' } })).toEqual({ messageId: 4, seq: 9, revision: 2, name: 'go' });
    expect(cardActionMark({})).toBeNull();
  });
});
