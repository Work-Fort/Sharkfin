// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { AgentCard } from '../../src/lib/agent-card';
import { boundPaths, formatUpdatedAt, fieldOrder, keepTypedText } from '../../src/lib/card-update';
import { cardClosed, cardUpdatedAt, withCardUpdate } from '../../src/lib/card-action';

const card = (dataModel: Record<string, unknown>, extra: unknown[] = [], revision = 1): AgentCard => ({
  surfaceId: 'main',
  revision,
  messages: [
    {
      version: '1.0',
      createSurface: {
        surfaceId: 'main',
        dataModel,
        components: [
          { id: 'root', component: 'Column', children: ['name', 'note'] },
          { id: 'name', component: 'TextField', label: 'Name', value: { '@path': '/name' } },
          { id: 'note', component: 'TextField', label: 'Note', value: { '@path': '/note' } },
          ...extra,
        ],
      },
    },
  ],
});
const dm = (c: AgentCard) => (c.messages[0] as { createSurface: { dataModel?: unknown } }).createSurface.dataModel;

describe('typed text survives an update', () => {
  it('keeps what was typed when the path exists and the agent did not change it', () => {
    const prev = card({ name: '', note: 'n' });
    const next = card({ name: '', note: 'n' }, [{ id: 'extra', component: 'Text', text: 'new' }], 2);
    const out = keepTypedText(prev, next, { name: 'Ada', note: 'n' });
    expect(dm(out.card)).toEqual({ name: 'Ada', note: 'n' });
    expect(out.replaced).toEqual([]);
    expect(out.card.revision).toBe(2);
  });

  it('the agent wins where it changed the path, and says which field', () => {
    const prev = card({ name: '', note: 'n' });
    const next = card({ name: 'Grace', note: 'n' }, [], 2);
    const out = keepTypedText(prev, next, { name: 'Ada', note: 'typed note' });
    expect(dm(out.card)).toEqual({ name: 'Grace', note: 'typed note' });
    expect(out.replaced).toEqual(['Name']);
  });

  it('a path nobody binds or holds any more is dropped, and says so', () => {
    const prev = card({ name: '', gone: '' });
    const next = card({ name: '' }, [], 2);
    const out = keepTypedText(prev, next, { name: 'Ada', gone: 'typed' });
    expect(dm(out.card)).toEqual({ name: 'Ada' });
    expect(out.replaced).toEqual(['/gone']);
  });

  it('a field bound but absent from the model keeps what was typed', () => {
    const prev = card({});
    const next = card({}, [], 2);
    const out = keepTypedText(prev, next, { name: 'Ada' });
    expect(dm(out.card)).toEqual({ name: 'Ada' });
  });

  it('does nothing without a live model, and never changes the inputs', () => {
    const prev = card({ name: '' });
    const next = card({ name: 'x' }, [], 2);
    const before = JSON.stringify(next);
    expect(keepTypedText(prev, next, undefined).card).toBe(next);
    keepTypedText(prev, next, { name: 'Ada' });
    expect(JSON.stringify(next)).toBe(before);
  });

  it('lists the bound paths with their labels', () => {
    expect([...boundPaths(card({}))]).toEqual([['/name', 'Name'], ['/note', 'Note']]);
  });
});

describe('the card.updated push in a message list', () => {
  const list = [{ id: 1, metadata: { a2ui_card: { revision: 1 }, other: true } }, { id: 2 }];
  it('puts the card, its time and closed into the metadata only of that message', () => {
    const next = withCardUpdate(list, { messageId: 1, revision: 2, updatedAt: '2026-12-20T10:00:00Z', card: { revision: 2 } });
    expect(next[0]!.metadata).toMatchObject({ a2ui_card: { revision: 2 }, a2ui_card_updated_at: '2026-12-20T10:00:00Z', other: true });
    expect(cardUpdatedAt(next[0]!.metadata)).toBe('2026-12-20T10:00:00Z');
    expect(cardClosed(next[0]!.metadata)).toBe(false);
    expect(next[1]).toBe(list[1]);
    const closed = withCardUpdate(next, { messageId: 1, revision: 3, updatedAt: '2026-12-20T10:01:00Z', closed: true, card: { revision: 3 } });
    expect(cardClosed(closed[0]!.metadata)).toBe(true);
  });
  it('ignores an older revision and an unknown message', () => {
    expect(withCardUpdate(list, { messageId: 1, revision: 1, updatedAt: '2026-12-20T10:00:00Z', card: { revision: 1 } })).toBe(list);
    expect(withCardUpdate(list, { messageId: 9, revision: 5, updatedAt: '2026-12-20T10:00:00Z', card: {} })).toBe(list);
  });
});

describe('formatUpdatedAt', () => {
  it('shows only the time for an update made today', () => {
    const now = new Date();
    const iso = new Date(now.getTime() - 60_000).toISOString();
    if (new Date(iso).toDateString() !== now.toDateString()) return; // a minute past midnight
    expect(formatUpdatedAt(iso, now)).not.toMatch(/Today|Yesterday/);
  });
  it('adds the date for an update made on another day', () => {
    const now = new Date('2026-12-20T12:00:00Z');
    expect(formatUpdatedAt('2026-12-19T12:00:00Z', now)).toMatch(/^Yesterday .*\d/);
    const older = formatUpdatedAt('2026-12-10T12:00:00Z', now);
    expect(older).toMatch(/December 10/);
    expect(older).toMatch(/\d:\d\d|\d{2}/);
  });
});

describe('fieldOrder', () => {
  const card = (components: unknown[]) => ({ messages: [{ version: '1.0', createSurface: { components } }] });
  const txt = (id: string) => ({ id, component: 'TextField', label: id });
  it('lists the fields in drawn order', () => {
    const c = card([{ id: 'root', component: 'Column', children: ['b', 'a'] }, txt('a'), txt('b')]);
    expect(fieldOrder(c)?.map((f) => f.id)).toEqual(['b', 'a']);
  });
  it('is not certain for a template list, a missing child or a component used twice', () => {
    expect(fieldOrder(card([{ id: 'root', component: 'Column', children: { componentId: 'a', path: '/x' } }, txt('a')]))).toBeNull();
    expect(fieldOrder(card([{ id: 'root', component: 'Column', children: ['gone'] }]))).toBeNull();
    expect(fieldOrder(card([{ id: 'root', component: 'Column', children: ['a', 'a'] }, txt('a')]))).toBeNull();
    expect(fieldOrder(card([{ id: 'root', component: 'Tabs', tabs: [] }]))).toBeNull();
  });
});
