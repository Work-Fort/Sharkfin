// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { flush } from 'solid-js';
import { mouseInput, touchInput, watchTouchInput } from '../../src/lib/touch-input';

describe('touchInput', () => {
  let stop: () => void;
  beforeEach(() => {
    stop = watchTouchInput();
  });
  afterEach(() => stop());

  function after(type: string, pointerType: string, x: number, y = 10): boolean {
    const e = new Event(type, { bubbles: true });
    for (const [k, value] of Object.entries({ pointerType, clientX: x, clientY: y })) Object.defineProperty(e, k, { value });
    document.body.dispatchEvent(e);
    flush();
    return touchInput();
  }

  it('follows the finger or the mouse in use', () => {
    expect(after('pointerdown', 'touch', 10)).toBe(true);
    expect(after('pointermove', 'pen', 60)).toBe(true);
    expect(after('pointermove', 'mouse', 90)).toBe(false);
    expect(after('pointerdown', 'touch', 10)).toBe(true);
    expect(after('pointerdown', 'mouse', 10)).toBe(false);
  });

  it('does not take the mouse move a browser makes up after a tap for a mouse', () => {
    after('pointerdown', 'touch', 10);
    expect(after('pointermove', 'mouse', 10)).toBe(true);
    expect(after('pointermove', 'mouse', 10)).toBe(true);
    expect(after('pointermove', 'mouse', 14)).toBe(false);
  });

  it('knows whether the mouse was used after the last key', () => {
    after('pointerdown', 'mouse', 10);
    expect(mouseInput()).toBe(true);
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
    flush();
    expect(mouseInput()).toBe(false);
    after('pointermove', 'mouse', 10);
    expect(mouseInput()).toBe(false);
    after('pointermove', 'mouse', 40);
    expect(mouseInput()).toBe(true);
  });

  it('takes Tab for a keyboard, and stops when no one needs it', () => {
    after('pointerdown', 'touch', 10);
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
    flush();
    expect(touchInput()).toBe(false);
    stop();
    expect(after('pointerdown', 'touch', 10)).toBe(false);
    stop = watchTouchInput();
  });
});
