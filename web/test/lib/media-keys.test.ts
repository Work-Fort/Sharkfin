// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { keepSeekKeys } from '../../src/lib/media-keys';

/**
 * A clip whose own controls can hold the focus, as a browser's native controls do: jsdom has none, so where the
 * focus is stands in a variable that `matches` reads.
 */
function clip() {
  const media = document.createElement('audio');
  document.body.append(media);
  let focus: 'none' | 'controls' | 'clip' = 'none';
  vi.spyOn(media, 'matches').mockImplementation((selector: string) => {
    if (selector === ':focus-within') return focus !== 'none';
    if (selector === ':focus') return focus === 'clip';
    return false;
  });
  const focusSpy = vi.spyOn(media, 'focus').mockImplementation(() => {
    focus = 'clip';
  });
  /** The focus comes into the controls from outside the clip. */
  const intoControls = () => {
    focus = 'controls';
    media.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
  };
  const leave = () => {
    focus = 'none';
    media.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
  };
  /** The focus moves within the clip, which the page does not see as focusin or focusout. */
  const within = (to: 'controls' | 'clip') => {
    focus = to;
  };
  return { media, focusSpy, intoControls, leave, within, where: () => focus };
}

const pointer = (type: 'pointerdown' | 'pointerup' | 'pointercancel', pointerId = 1) => {
  const e = new Event(type, { bubbles: true });
  Object.defineProperty(e, 'pointerId', { value: pointerId });
  window.dispatchEvent(e);
};

describe('keepSeekKeys', () => {
  let stops: Array<() => void>;

  beforeEach(() => {
    vi.useFakeTimers();
    stops = [];
  });

  afterEach(() => {
    for (const stop of stops) stop();
    // Let any pending keydown flag lapse before the next test.
    vi.runAllTimers();
    vi.useRealTimers();
    vi.restoreAllMocks();
    document.body.replaceChildren();
  });

  const keep = (media: HTMLMediaElement) => stops.push(keepSeekKeys(media));

  it('moves the focus on to the clip only once the click on its controls is over', () => {
    const c = clip();
    keep(c.media);
    pointer('pointerdown');
    c.intoControls();
    // Still pressed: the control keeps the focus, so the release still activates it.
    vi.runAllTimers();
    expect(c.focusSpy).not.toHaveBeenCalled();
    pointer('pointerup');
    // The click the release ends comes in the same task, so the focus waits for the next one.
    expect(c.focusSpy).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(c.focusSpy).toHaveBeenCalledTimes(1);
    expect(c.focusSpy).toHaveBeenCalledWith({ preventScroll: true });
    expect(c.where()).toBe('clip');
  });

  it('keeps the focus in the controls for the whole of a drag along the timeline', () => {
    const c = clip();
    keep(c.media);
    pointer('pointerdown');
    c.intoControls();
    for (let i = 0; i < 3; i++) {
      c.media.dispatchEvent(new Event('seeked'));
      vi.runAllTimers();
    }
    expect(c.focusSpy).not.toHaveBeenCalled();
    pointer('pointercancel');
    vi.runAllTimers();
    expect(c.focusSpy).toHaveBeenCalledTimes(1);
  });

  it('moves the focus again after a later click on the controls', () => {
    const c = clip();
    keep(c.media);
    pointer('pointerdown');
    c.intoControls();
    pointer('pointerup');
    vi.runAllTimers();
    expect(c.where()).toBe('clip');
    // A second click, on the pause button: the focus moves within the clip.
    pointer('pointerdown');
    c.within('controls');
    c.media.dispatchEvent(new Event('pause'));
    vi.runAllTimers();
    expect(c.focusSpy).toHaveBeenCalledTimes(1);
    pointer('pointerup');
    vi.runAllTimers();
    expect(c.focusSpy).toHaveBeenCalledTimes(2);
  });

  it('moves focus that came without a pointer on in the next task', () => {
    const c = clip();
    keep(c.media);
    c.intoControls();
    expect(c.focusSpy).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(c.focusSpy).toHaveBeenCalledTimes(1);
  });

  it('leaves focus that Tab brought into the controls there', () => {
    const c = clip();
    keep(c.media);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }));
    c.intoControls();
    vi.runAllTimers();
    // Playing from the keyboard keeps it there too.
    c.media.dispatchEvent(new Event('play'));
    vi.runAllTimers();
    expect(c.focusSpy).not.toHaveBeenCalled();
    expect(c.where()).toBe('controls');
  });

  it('does not move the focus once it has left the clip', () => {
    const c = clip();
    keep(c.media);
    c.intoControls();
    c.leave();
    vi.runAllTimers();
    expect(c.focusSpy).not.toHaveBeenCalled();
  });

  it('does nothing after it is stopped, even for a click under way', () => {
    const c = clip();
    const stop = keepSeekKeys(c.media);
    pointer('pointerdown');
    c.intoControls();
    stop();
    pointer('pointerup');
    vi.runAllTimers();
    c.intoControls();
    vi.runAllTimers();
    expect(c.focusSpy).not.toHaveBeenCalled();
  });

  it('gives up waiting for a release when the window loses the focus', () => {
    const c = clip();
    keep(c.media);
    pointer('pointerdown');
    c.intoControls();
    window.dispatchEvent(new Event('blur'));
    vi.runAllTimers();
    expect(c.focusSpy).toHaveBeenCalledTimes(1);
  });
});
