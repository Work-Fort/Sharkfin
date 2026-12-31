// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { AgentCard } from '../../src/lib/agent-card';
import cases from '../../../pkg/daemon/testdata/card_text_cases.json';
import {
  actionText,
  cardActionMark,
  cardFor,
  cardHasEvents,
  cardMarkLabel,
  cardReaders,
  cleanText,
  isPlainText,
  newClickId,
  readersNotice,
  stripCardRef,
} from '../../src/lib/card-action';

describe('isPlainText (same cases as the server)', () => {
  it.each(cases.plain)('%j is plain', (s) => expect(isPlainText(s)).toBe(true));
  it.each(cases.markdown)('%j is Markdown', (s) => expect(isPlainText(s)).toBe(false));
});

describe('a Markdown label never counts as the same text', () => {
  it.each(cases.markdown.filter((s) => !s.includes('\n')))('%j', (label) => {
    const c = card(...button('b', label, { name: 'x', userMessage: label }));
    expect(actionText(c, { name: 'x', sourceComponentId: 'b' })?.needsConfirm).toBe(true);
  });
});

describe('cleanText', () => {
  it('keeps line breaks and trims only the ends', () => {
    expect(cleanText('  \r\na\r\n\nb  c \n')).toBe('a\n\nb  c');
  });
});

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
    expect(readersNotice('worker', null)).toContain('@worker');
    expect(readersNotice('worker', null)).not.toContain('and the one that gets its replies');
    expect(readersNotice('worker', ['lead'])).toContain('@worker, @lead');
    expect(readersNotice('worker', ['Worker'])).not.toContain('@worker, @Worker');
    expect(readersNotice('worker', [])).toContain('Only text you agree to post appears in the channel.');
    expect(readersNotice('worker', [])).not.toContain('not in the channel');
  });
  it('reads the saved readers, null for a card sent before', () => {
    expect(cardReaders({ a2ui_card_readers: ['lead', 3] })).toEqual(['lead']);
    expect(cardReaders({ a2ui_card_readers: [] })).toEqual([]);
    expect(cardReaders({})).toBeNull();
  });
  it('words the mark by where the text came from, and strips the bracket', () => {
    expect(cardMarkLabel('fixed', 'bob')).toBe('written by the card, not typed by bob');
    expect(cardMarkLabel('bound', 'bob')).not.toContain('not typed');
    expect(stripCardRef('@asker [card #design#12, action 5] hello\nthere')).toBe('@asker hello\nthere');
    expect(stripCardRef('plain')).toBe('plain');
  });
  it('reads the for list and the card mark', () => {
    expect(cardFor({ a2ui_card_for: ['kazw', 3] })).toEqual(['kazw']);
    expect(cardFor(undefined)).toEqual([]);
    expect(cardActionMark({ a2ui_card_action: { message_id: 4, seq: 9, revision: 2, name: 'go', text: 'fixed' } })).toEqual({ messageId: 4, seq: 9, revision: 2, name: 'go', text: 'fixed' });
    expect(cardActionMark({ a2ui_card_action: { seq: 9 } })?.text).toBe('bound');
    expect(cardActionMark({})).toBeNull();
  });
});

describe('readersNotice on a card with lookups', () => {
  const rest = ' It can then be read by @bot (the agent that sent this card) and you. Only text you agree to post appears in the channel.';
  it.each([
    ['off', 'What you type is sent only when you press a button.'],
    ['action', 'What you type is sent only when you press Enter or a button.'],
    ['live', 'Live search is on: what you type in a search field is sent to @bot while you type. Other fields are sent only when you press a button.'],
  ] as const)('%s', (lookups, first) => {
    expect(readersNotice('bot', null, lookups)).toBe(first + rest);
  });
});
