// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, it, expect } from 'vitest';
import type { AgentCard } from '../../src/lib/agent-card';
import { captureFocus, componentType, restoreFocus, samePlace } from '../../src/lib/card-focus';

const card = (dataModel: Record<string, unknown>, components: unknown[] = [{ id: 'name', component: 'TextField' }]): AgentCard => ({
  surfaceId: 'main',
  revision: 1,
  messages: [{ version: '1.0', createSurface: { surfaceId: 'main', dataModel, components } }],
});
const draw = (html: string): HTMLElement => {
  const el = document.createElement('div');
  el.innerHTML = html;
  document.body.appendChild(el);
  return el;
};
const input = (id: string, path = '/') => `<div data-a2ui-id="${id}" data-a2ui-path="${path}"><input></div>`;
afterEach(() => document.body.replaceChildren());

describe('samePlace', () => {
  const items = (...names: string[]) => card({ items: names.map((name) => ({ name })), other: 1 });
  it('is certain outside a template', () => expect(samePlace(card({}), card({ a: 1 }), '/')).toBe(true));
  it('is certain in a list the agent left alone', () => {
    expect(samePlace(items('a', 'b'), { ...items('a', 'b'), revision: 2 }, '/items/1')).toBe(true);
  });
  it('is not certain in a list that changed in any way, or that is gone', () => {
    expect(samePlace(items('a', 'b'), items('new', 'a', 'b'), '/items/1')).toBe(false);
    expect(samePlace(items('a', 'b'), items('b', 'a'), '/items/1')).toBe(false);
    expect(samePlace(items('a', 'b'), items('a', 'b', 'c'), '/items/1')).toBe(false);
    expect(samePlace(items('a'), card({}), '/items/0')).toBe(false);
    expect(samePlace(card({}), card({}), '/items/0')).toBe(false);
  });
});

describe('componentType', () => {
  it('needs exactly one component with the ID', () => {
    const f = { id: 'x', component: 'TextField' };
    expect(componentType(card({}, [f]), 'x')).toBe('TextField');
    expect(componentType(card({}, [f, f]), 'x')).toBeNull();
    expect(componentType(card({}, []), 'x')).toBeNull();
  });
});

describe('captureFocus and restoreFocus', () => {
  it('puts the focus and the cursor back into the same field', async () => {
    const old = draw(input('name'));
    const field = old.querySelector('input')!;
    field.value = 'Ada';
    field.focus();
    field.setSelectionRange(1, 2);
    const want = captureFocus(old, card({}))!;
    expect(want).toMatchObject({ id: 'name', path: '/', start: 1, end: 2 });
    old.remove();
    const now = draw(input('other') + input('name'));
    const target = now.querySelectorAll('input')[1]!;
    target.value = 'Ada';
    await restoreFocus(now, want, card({}), card({}), () => true);
    expect(document.activeElement).toBe(target);
    expect([target.selectionStart, target.selectionEnd]).toEqual([1, 2]);
  });
  it('remembers nothing when the ID and path match more than one element, or for a button', () => {
    const twice = draw(input('name') + input('name'));
    twice.querySelector('input')!.focus();
    expect(captureFocus(twice, card({}))).toBeNull();
    const b = draw('<div data-a2ui-id="go" data-a2ui-path="/"><button></button></div>');
    b.querySelector('button')!.focus();
    expect(captureFocus(b, card({}, [{ id: 'go', component: 'Button' }]))).toBeNull();
  });
  it('restores nothing into a field drawn twice, of another type, or when the person went elsewhere', async () => {
    const old = draw(input('name'));
    old.querySelector('input')!.focus();
    const want = captureFocus(old, card({}))!;
    old.remove();
    const twice = draw(input('name') + input('name'));
    await restoreFocus(twice, want, card({}), card({}), () => true);
    expect(document.activeElement).toBe(document.body);
    twice.remove();
    const one = draw(input('name'));
    await restoreFocus(one, want, card({}), card({}, [{ id: 'name', component: 'CheckBox' }]), () => true);
    expect(document.activeElement).toBe(document.body);
    const elsewhere = draw('<input>').querySelector('input')!;
    elsewhere.focus();
    await restoreFocus(one, want, card({}), card({}), () => true);
    expect(document.activeElement).toBe(elsewhere);
  });
});
