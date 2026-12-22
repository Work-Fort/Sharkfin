// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { AgentCard } from './agent-card';
import { ErrorGate, cardHasInputs, modelEdited, reportCode, reportFromDetail, reportFromMessage } from './card-errors';

const card = (components: unknown[], dataModel?: unknown): AgentCard =>
  ({ surfaceId: 'main', revision: 1, messages: [{ version: '1.0', createSurface: { surfaceId: 'main', components, ...(dataModel ? { dataModel } : {}) } }] }) as unknown as AgentCard;

const form = card([{ id: 'root', component: 'TextField', label: 'N', value: { '@path': '/name' } }], { name: '' });

describe('reportCode', () => {
  it('passes the spec codes unchanged and drops the rest, FUNCTION_FAILED too', () => {
    expect(reportCode('VALIDATION_FAILED')).toBe('VALIDATION_FAILED');
    expect(reportCode('UNALLOWED_CHILD')).toBe('UNALLOWED_CHILD');
    expect(reportCode('EXPRESSION_ERROR')).toBe('EXPRESSION_ERROR');
    expect(reportCode('FUNCTION_FAILED')).toBeNull();
    expect(reportCode('BLOCKED_URL')).toBeNull();
    expect(reportCode(42)).toBeNull();
  });
});

describe('reports hold no text', () => {
  it('reads only the code, component and path', () => {
    expect(reportFromDetail({ code: 'VALIDATION_FAILED', componentId: 'a', message: 'typed secret', details: { v: 'typed secret' } } as never)).toEqual({ code: 'VALIDATION_FAILED', componentId: 'a' });
    expect(reportFromMessage({ error: { code: 'VALIDATION_FAILED', surfaceId: 's', path: '/components/0', message: 'typed secret' } })).toEqual({ code: 'VALIDATION_FAILED', path: '/components/0' });
    expect(reportFromMessage({ error: { code: 'EXPRESSION_ERROR', surfaceId: 's', componentId: 'bad', message: 'typed secret' } })).toEqual({ code: 'EXPRESSION_ERROR', componentId: 'bad' });
    expect(reportFromMessage({ error: { code: 'EXPRESSION_ERROR', surfaceId: 's', componentId: 7 } })).toEqual({ code: 'EXPRESSION_ERROR' });
    expect(reportFromMessage({ action: {} })).toBeNull();
    expect(reportFromDetail({ code: 'BLOCKED_URL' })).toBeNull();
  });
});

describe('modelEdited', () => {
  it('is false for the card as sent, true for any typed, ticked or chosen value', () => {
    expect(modelEdited(form, { name: '' })).toBe(false);
    expect(modelEdited(form, { name: 'x' })).toBe(true);
    expect(modelEdited(card([{ id: 'root', component: 'CheckBox' }], { ok: false }), { ok: true })).toBe(true);
    expect(modelEdited(card([{ id: 'root', component: 'ChoicePicker' }], { pick: ['a'] }), { pick: ['b'] })).toBe(true);
    expect(modelEdited(card([{ id: 'root', component: 'Slider' }], { n: 1 }), { n: 2 })).toBe(true);
    expect(modelEdited(card([{ id: 'root', component: 'DateTimeInput' }], { d: '2026-01-01' }), { d: '2026-01-02' })).toBe(true);
  });
  it('can not tell when the model is unreadable and the card has inputs', () => {
    expect(modelEdited(form, undefined)).toBe(true);
    expect(modelEdited(card([{ id: 'root', component: 'Text', text: 'hi' }]), undefined)).toBe(false);
    expect(cardHasInputs(form)).toBe(true);
  });
});

describe('ErrorGate', () => {
  it('lets a card broken as sent report', () => {
    expect(new ErrorGate().allow(form, { name: '' }, false)).toBe(true);
  });
  it('closes for good at the first input, also when it is undone', () => {
    const g = new ErrorGate();
    g.touch();
    expect(g.allow(form, { name: '' }, false)).toBe(false);
    const g2 = new ErrorGate();
    expect(g2.allow(form, { name: 'x' }, false)).toBe(false);
    expect(g2.allow(form, { name: '' }, false)).toBe(false); // undone
  });
  it('sends nothing for a revision that carries typed text over', () => {
    expect(new ErrorGate().allow(form, { name: '' }, true)).toBe(false);
  });
  it('sends nothing when it can not tell', () => {
    expect(new ErrorGate().allow(form, undefined, false)).toBe(false);
  });
});
