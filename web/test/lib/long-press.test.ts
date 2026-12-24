// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LONG_PRESS_MS, watchLongPress } from '../../src/lib/long-press';

describe('watchLongPress', () => {
  let root: HTMLElement;
  let stop: () => void;
  const pressed = vi.fn();
  const $ = (selector: string) => root.querySelector<HTMLElement>(selector)!;

  function pointer(type: string, target: EventTarget, init: Partial<PointerEventInit> = {}) {
    const e = new Event(type, { bubbles: true, cancelable: true, composed: true });
    const values = { pointerId: 1, pointerType: 'touch', isPrimary: true, clientX: 10, clientY: 10, ...init };
    for (const [k, value] of Object.entries(values)) Object.defineProperty(e, k, { value });
    target.dispatchEvent(e);
  }
  const click = (target: EventTarget, detail = 1) => {
    const e = new MouseEvent('click', { bubbles: true, cancelable: true, detail });
    target.dispatchEvent(e);
    return e;
  };
  const contextMenu = (target: EventTarget) => {
    const e = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    target.dispatchEvent(e);
    return e;
  };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    pressed.mockReset();
    root = document.createElement('div');
    root.innerHTML = `<div class="item"><a>link</a><input><dialog><p>over the list</p></dialog></div><i>gap</i>`;
    document.body.append(root);
    stop = watchLongPress(root, '.item', pressed);
  });
  afterEach(() => {
    stop();
    root.remove();
    vi.useRealTimers();
  });

  it('reports the item a finger rested on, once', () => {
    pointer('pointerdown', $('a'));
    vi.advanceTimersByTime(LONG_PRESS_MS - 1);
    expect(pressed).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(pressed).toHaveBeenCalledExactlyOnceWith($('.item'));
    vi.advanceTimersByTime(5000);
    expect(pressed).toHaveBeenCalledTimes(1);
  });

  it('takes small tremors, but not a drag, an early lift or a second finger', () => {
    const { item, down } = { item: $('.item'), down: () => pointer('pointerdown', $('.item')) };
    down();
    pointer('pointermove', item, { clientY: 30 });
    vi.advanceTimersByTime(1000);
    down();
    pointer('pointerup', item);
    vi.advanceTimersByTime(1000);
    down();
    pointer('pointerdown', item, { pointerId: 2, isPrimary: false });
    vi.advanceTimersByTime(1000);
    expect(pressed).not.toHaveBeenCalled();
    down();
    pointer('pointermove', item, { clientY: 14 });
    vi.advanceTimersByTime(1000);
    expect(pressed).toHaveBeenCalledTimes(1);
  });

  it('ignores a mouse, fields, overlays opened from an item, and the space between items', () => {
    pointer('pointerdown', $('.item'), { pointerType: 'mouse' });
    vi.advanceTimersByTime(1000);
    for (const selector of ['input', 'dialog p', 'i']) {
      pointer('pointerdown', $(selector));
      vi.advanceTimersByTime(1000);
    }
    expect(pressed).not.toHaveBeenCalled();
  });

  it('ignores a press that stops a fling, but not one after the app moved the list', () => {
    root.dispatchEvent(new Event('scroll'));
    pointer('pointerdown', $('.item'));
    vi.advanceTimersByTime(1000);
    expect(pressed).toHaveBeenCalledTimes(1);
    pointer('pointerup', $('.item'));

    pointer('pointerdown', $('.item'));
    pointer('pointercancel', $('.item'));
    root.dispatchEvent(new Event('scroll'));
    pointer('pointerdown', $('.item'));
    vi.advanceTimersByTime(1000);
    expect(pressed).toHaveBeenCalledTimes(1);
  });

  it("drops the browser's menu and click of that press only", () => {
    pointer('pointerdown', $('a'));
    // The browser's long press may come first.
    expect(contextMenu($('a')).defaultPrevented).toBe(true);
    expect(pressed).toHaveBeenCalledTimes(1);
    pointer('pointerup', document.body);
    expect(click($('a')).defaultPrevented).toBe(true);
    expect(click($('a')).defaultPrevented).toBe(false);
    expect(contextMenu($('a')).defaultPrevented).toBe(false);

    // A tap elsewhere right after it counts.
    pointer('pointerdown', $('a'));
    vi.advanceTimersByTime(LONG_PRESS_MS);
    pointer('pointerup', document.body);
    pointer('pointerdown', document.body);
    pointer('pointerup', document.body);
    expect(click(document.body).defaultPrevented).toBe(false);
  });
});
