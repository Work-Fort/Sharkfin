// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ACTIVITY_INTERVAL_MS, addActivityArea, startUIActivity } from '../../src/lib/ui-activity';

describe('AutoAwaySettingsAndForegroundActivitySignal: ui_activity', () => {
  let chat: HTMLElement;
  let other: HTMLElement;
  let send: ReturnType<typeof vi.fn<() => boolean>>;
  let cleanup: Array<() => void>;
  let visibility: DocumentVisibilityState;

  const fire = (el: EventTarget, type: string, init: object = {}) =>
    el.dispatchEvent(Object.assign(new Event(type, { bubbles: true, composed: true }), init));
  const start = () => {
    const stop = startUIActivity({ send, isGenuine: () => true });
    cleanup.push(stop);
    return stop;
  };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['performance'] });
    visibility = 'visible';
    vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
    chat = document.body.appendChild(document.createElement('div'));
    other = document.body.appendChild(document.createElement('div'));
    send = vi.fn(() => true);
    cleanup = [addActivityArea(chat)];
  });
  afterEach(() => {
    for (const fn of cleanup) fn();
    document.body.replaceChildren();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it.each(['pointerdown', 'keydown', 'wheel', 'touchstart', 'touchmove'])('signals %s in Sharkfin, without its content', (type) => {
    start();
    fire(chat, type, { key: 'x' });
    expect(send.mock.calls).toEqual([[]]);
  });

  it('signals at most once per interval', () => {
    start();
    for (let i = 0; i < 5; i++) fire(chat, 'keydown');
    expect(send).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(ACTIVITY_INTERVAL_MS - 1);
    fire(chat, 'keydown');
    expect(send).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(1);
    expect(send).toHaveBeenCalledTimes(1); // nothing by itself
    fire(chat, 'keydown');
    expect(send).toHaveBeenCalledTimes(2);
  });

  it('tries again with the next input when it could not send', () => {
    send.mockReturnValueOnce(false);
    start();
    fire(chat, 'keydown');
    fire(chat, 'keydown');
    fire(chat, 'keydown');
    expect(send).toHaveBeenCalledTimes(2);
  });

  it('ignores a hidden page, focus, visibility and scrolling without input', () => {
    start();
    visibility = 'hidden';
    fire(chat, 'keydown');
    fire(document, 'visibilitychange');
    visibility = 'visible';
    fire(document, 'visibilitychange');
    fire(window, 'focus');
    fire(chat, 'focusin');
    fire(chat, 'scroll');
    expect(send).not.toHaveBeenCalled();
  });

  it('ignores a pointer that is still, also where it is when the page is shown again', () => {
    start();
    const move = (x: number) => fire(chat, 'pointermove', { screenX: x, screenY: 1 });
    move(1);
    move(1);
    fire(document, 'visibilitychange');
    move(50);
    expect(send).not.toHaveBeenCalled();
    move(51);
    expect(send).toHaveBeenCalledTimes(1);
  });

  it('ignores the rest of the page, and keys on the body unless the last press was in Sharkfin', () => {
    start();
    fire(other, 'pointerdown');
    fire(other, 'keydown');
    fire(document.body, 'keydown');
    expect(send).not.toHaveBeenCalled();
    fire(chat, 'pointerdown');
    vi.advanceTimersByTime(ACTIVITY_INTERVAL_MS);
    fire(document.body, 'keydown');
    expect(send).toHaveBeenCalledTimes(2);
  });

  it('ignores events made by scripts, and everything once stopped', () => {
    cleanup.push(startUIActivity({ send }));
    fire(chat, 'keydown');
    start()();
    fire(chat, 'keydown');
    expect(send).not.toHaveBeenCalled();
  });
});
