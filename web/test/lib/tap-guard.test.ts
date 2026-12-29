// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { guardTaps, SCROLL_SETTLE_MS, TAP_SLOP_PX } from '../../src/lib/tap-guard';

let stop: () => void;
let now = 0;
let picked: string[];

beforeEach(() => {
  now = 10_000;
  picked = [];
  vi.spyOn(performance, 'now').mockImplementation(() => now);
});
afterEach(() => {
  stop();
  vi.restoreAllMocks();
  document.body.innerHTML = '';
});

/** Outer box > (shadow root >) root > inner box > row, and a field beside the inner box. */
function build(shadow = false) {
  const [outer, host, root, inner, row] = Array.from({ length: 5 }, () => document.createElement('div'));
  const field = document.createElement('input');
  row.className = 'row';
  inner.append(row);
  root.append(field, inner);
  (shadow ? host.attachShadow({ mode: 'open' }) : host).append(root);
  outer.append(host);
  document.body.append(outer);
  // As a Voidable row: void-click from its own click.
  row.addEventListener('click', () => row.dispatchEvent(new CustomEvent('void-click', { bubbles: true, composed: true })));
  row.addEventListener('void-click', () => picked.push('row'));
  stop = guardTaps(root, '.row');
  return { outer, root, inner, row, field };
}

function pointer(el: Element, type: string, y = 0, pointerType = 'touch') {
  const e = new MouseEvent(type, { bubbles: true, composed: true, clientX: 0, clientY: y });
  Object.defineProperties(e, { pointerId: { value: 1 }, pointerType: { value: pointerType }, isPrimary: { value: true } });
  el.dispatchEvent(e);
}
const click = (el: Element, detail = 1) => el.dispatchEvent(new MouseEvent('click', { bubbles: true, composed: true, cancelable: true, detail }));
const scroll = (el: EventTarget) => el.dispatchEvent(new Event('scroll'));
function tap(el: Element, pointerType = 'touch', dy = 0) {
  pointer(el, 'pointerdown', 0, pointerType);
  pointer(el, 'pointermove', dy, pointerType);
  pointer(el, 'pointerup', dy, pointerType);
  click(el);
}

/** A finger that the browser scrolls with: it takes the pointer, and only touch events tell when it lifts. */
function scrollBy(el: Element, box: EventTarget, lift = true) {
  pointer(el, 'pointerdown');
  pointer(el, 'pointercancel');
  scroll(box);
  if (lift) touchEnd(el);
}
const touchEnd = (el: Element) => el.dispatchEvent(new Event('touchend', { bubbles: true, composed: true }));

describe('guardTaps', () => {
  for (const shadow of [false, true]) {
    for (const box of ['outer', 'root', 'inner', 'document'] as const) {
      it(`drops a tap while ${box} scrolls${shadow ? ', in a shadow root' : ''}`, () => {
        const els = build(shadow);
        const scroller = box === 'document' ? document : els[box];
        scrollBy(els.row, scroller);
        now += SCROLL_SETTLE_MS - 1;
        scroll(scroller);
        now += SCROLL_SETTLE_MS - 1;
        tap(els.row);
        expect(picked, 'while it coasts').toEqual([]);

        now += SCROLL_SETTLE_MS;
        pointer(els.row, 'pointerdown');
        scroll(scroller);
        pointer(els.row, 'pointerup');
        click(els.row);
        expect(picked, 'during the press').toEqual([]);

        now += SCROLL_SETTLE_MS;
        tap(els.row);
        expect(picked, 'once it stands still').toEqual(['row']);
      });

      it(`keeps a tap right after the app scrolled ${box}${shadow ? ', in a shadow root' : ''}`, () => {
        const els = build(shadow);
        const scroller = box === 'document' ? document : els[box];
        scroll(scroller);
        tap(els.row);
        expect(picked, 'without a touch before').toEqual(['row']);
        scroll(scroller);
        tap(els.row);
        expect(picked, 'just after a tap').toEqual(['row', 'row']);
        scrollBy(els.row, scroller);
        now += SCROLL_SETTLE_MS;
        scroll(scroller);
        tap(els.row);
        expect(picked, 'after a touch scroll has ended').toEqual(['row', 'row', 'row']);
      });
    }
  }

  it('drops a drag and keeps a tap that wobbles', () => {
    const { row } = build();
    tap(row, 'touch', TAP_SLOP_PX + 1);
    tap(row, 'pen', TAP_SLOP_PX + 1);
    expect(picked).toEqual([]);
    tap(row, 'touch', TAP_SLOP_PX);
    expect(picked).toEqual(['row']);
  });

  it('counts a drag that starts beside the guarded element', () => {
    const { row, outer } = build(true);
    scrollBy(outer, outer);
    tap(row);
    expect(picked).toEqual([]);
  });

  it('follows a finger that rests while it scrolls', () => {
    const { row, inner } = build();
    scrollBy(row, inner, false);
    now += 5 * SCROLL_SETTLE_MS;
    scroll(inner);
    touchEnd(row);
    tap(row);
    expect(picked).toEqual([]);
  });

  it('ignores a box that scrolls beside the pressed control', () => {
    const { row, field } = build();
    scrollBy(field, field);
    tap(row);
    expect(picked).toEqual(['row']);
  });

  it('drops a void-click sent before the click, and that click too', () => {
    const { row } = build();
    pointer(row, 'pointerdown');
    pointer(row, 'pointermove', 40);
    row.dispatchEvent(new CustomEvent('void-click', { bubbles: true, composed: true }));
    pointer(row, 'pointerup', 40);
    click(row);
    expect(picked).toEqual([]);
  });

  it('lets mouse, keyboard and assistive technology through', () => {
    const { row, outer } = build();
    scrollBy(row, outer);
    tap(row, 'mouse', 40);
    expect(picked).toEqual(['row']);
    // A drag whose click never came, then a key press.
    pointer(row, 'pointerdown');
    pointer(row, 'pointermove', 40);
    pointer(row, 'pointerup', 40);
    click(row, 0);
    expect(picked).toEqual(['row', 'row']);
  });

  it('stops when removed', () => {
    const { row } = build();
    stop();
    tap(row, 'touch', 40);
    expect(picked).toEqual(['row']);
  });
});
