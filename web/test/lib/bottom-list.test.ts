import { afterEach, describe, expect, it, vi } from 'vitest';
import { watchBottomList } from '../../src/lib/bottom-list';

const VIEW = 300;

/** A list with a layout: jsdom has none. As in WebKit, it only scrolls to whole pixels, and setting scrollTop stops the wheel. */
function setup(heights: number[], loadOlder?: () => void) {
  const scroller = document.createElement('div');
  const content = document.createElement('div');
  scroller.append(content);
  document.body.append(scroller);
  const sizes = [...heights];
  const rows = sizes.map(() => content.appendChild(Object.assign(document.createElement('div'), { className: 'row' })));
  const room = (side: 'marginTop' | 'paddingBottom') => parseFloat(content.style[side]) || 0;
  const total = () => sizes.reduce((sum, h) => sum + h, 0) + room('marginTop') + room('paddingBottom');
  const clamp = (value: number) => Math.max(0, Math.min(Math.trunc(value), Math.round(total()) - VIEW));
  let top = 0;
  // What the wheel still has to scroll.
  let turning = 0;
  Object.defineProperties(scroller, {
    clientHeight: { get: () => VIEW },
    clientWidth: { get: () => 400 },
    scrollHeight: { get: () => Math.round(total()) },
    scrollTop: {
      get: () => (top = clamp(top)),
      set: (value: number) => {
        turning = 0;
        top = clamp(value);
      },
    },
  });
  scroller.getBoundingClientRect = () => new DOMRect(0, 0, 400, VIEW);
  rows.forEach((row, i) => {
    row.getBoundingClientRect = () => new DOMRect(0, room('marginTop') + sizes.slice(0, i).reduce((sum, h) => sum + h, 0) - scroller.scrollTop, 400, sizes[i]);
  });
  const watch = watchBottomList(scroller, content, { rows: '.row', canLoadOlder: () => !!loadOlder, loadOlder: loadOlder ?? vi.fn() });
  const scrolled = () => scroller.dispatchEvent(new Event('scroll'));
  watch.settle();
  scrolled();
  return {
    scroller,
    sizes,
    /** What the resize observer and the browser do in a frame in which rows changed size. */
    frame: () => {
      watch.settle();
      scrolled();
    },
    scrollTo: (value: number) => {
      scroller.scrollTop = value;
      scrolled();
    },
    /** The wheel moves the list. The scroll event comes later, with the next frame. */
    wheel: (by: number) => {
      scroller.dispatchEvent(new WheelEvent('wheel', { deltaY: by }));
      scroller.scrollTop += by;
    },
    /** Turns the wheel without scrolling yet; `turn` scrolls the next `by` of it. */
    startWheel: (by: number) => {
      scroller.dispatchEvent(new WheelEvent('wheel', { deltaY: by }));
      turning = by;
    },
    turn: (by: number) => {
      const step = Math.sign(turning) * Math.min(by, Math.abs(turning));
      turning -= step;
      top = clamp(scroller.scrollTop + step);
      scrolled();
    },
    atEnd: () => scroller.scrollTop + VIEW === scroller.scrollHeight,
    topOf: (i: number) => rows[i]!.getBoundingClientRect().top,
    /** The mouse moves onto a row, or off the list. */
    mouse: (i: number | null, pointerType = 'mouse') => {
      const e = new MouseEvent('pointermove', { bubbles: true, composed: true, clientX: i ?? -1, clientY: 5 });
      Object.defineProperty(e, 'pointerType', { value: pointerType });
      (i === null ? document.body : rows[i]!).dispatchEvent(e);
    },
    /** A row is on its way out and no longer counts, as an answered card. */
    leave: (i: number) => rows[i]!.classList.remove('row'),
    stop: watch.stop,
  };
}

describe('watchBottomList', () => {
  afterEach(() => document.body.replaceChildren());

  it('does not drift while a row above folds up over many frames', () => {
    const list = setup([200, 200, 200, 200, 200, 200]);
    list.scrollTo(450);
    const place = list.topOf(2);
    for (let n = 1; n <= 15; n++) {
      list.sizes[0] = 200 - n * 10.3;
      list.frame();
      expect(Math.abs(list.topOf(2) - place)).toBeLessThanOrEqual(1);
    }
  });

  it('keeps the place that the reader scrolls to after a correction, also when it is the corrected one', () => {
    const list = setup([200, 200, 200, 200, 200, 200]);
    list.scrollTo(450);
    list.sizes[0] = 150;
    list.frame();
    const corrected = list.scroller.scrollTop;
    list.scrollTo(corrected + 120);
    list.scrollTo(corrected);
    const place = list.topOf(2);
    list.sizes[0] = 100;
    list.frame();
    expect(Math.abs(list.topOf(2) - place)).toBeLessThanOrEqual(1);
  });

  it('stays at the end as rows come and go', () => {
    const list = setup([200, 200, 200]);
    expect(list.scroller.scrollTop).toBe(300);
    list.sizes[2] = 90.5;
    list.frame();
    expect(list.scroller.scrollTop).toBe(191);
    list.sizes[2] = 260;
    list.frame();
    expect(list.scroller.scrollTop).toBe(360);
  });

  it('keeps the row under the mouse in place at the end, and goes back to the end once the mouse has left', () => {
    vi.useFakeTimers();
    const list = setup([200, 200, 200, 0]);
    list.mouse(2);
    const place = list.topOf(2);
    list.sizes[3] = 200;
    list.frame();
    expect(list.topOf(2)).toBe(place);
    list.sizes[0] = 260;
    list.frame();
    expect(list.topOf(2)).toBe(place);
    list.mouse(null);
    vi.advanceTimersByTime(1000);
    expect(list.scroller.scrollTop).toBe(560);
    list.stop();
    vi.useRealTimers();
  });

  it('does not hold the row that comes under a resting mouse when the one it was on goes', () => {
    const list = setup([200, 200, 200, 200]);
    list.mouse(3);
    // Folded up within one frame, as with reduced motion or on a busy machine: the row above is under the mouse at once.
    document.elementFromPoint = () => list.scroller.firstElementChild!.children[2]!;
    try {
      list.leave(3);
      list.sizes[3] = 0;
      list.frame();
      expect(list.atEnd()).toBe(true);
      list.sizes[2] = 260;
      list.frame();
      expect(list.atEnd()).toBe(true);
      expect(list.topOf(2)).toBe(40);
    } finally {
      delete (document as Partial<Document>).elementFromPoint;
      list.stop();
    }
  });

  it('lets the wheel scroll away from the row under the mouse while the list changes', () => {
    vi.useFakeTimers();
    const loadOlder = vi.fn();
    const list = setup([200, 200, 200, 200, 200, 200], loadOlder);
    loadOlder.mockClear();
    list.mouse(4);
    list.wheel(-1_000_000);
    list.sizes[5] = 260;
    list.frame();
    expect(list.scroller.scrollTop).toBe(0);
    expect(loadOlder).toHaveBeenCalled();
    vi.advanceTimersByTime(1000);
    expect(list.scroller.scrollTop).toBe(0);

    list.mouse(1);
    list.wheel(1_000_000);
    list.sizes[0] = 700;
    list.frame();
    expect(list.atEnd()).toBe(true);
    vi.advanceTimersByTime(1000);
    list.mouse(null);
    vi.advanceTimersByTime(1000);
    expect(list.atEnd()).toBe(true);
    list.sizes[5] = 400;
    list.frame();
    expect(list.atEnd()).toBe(true);
    list.stop();
    vi.useRealTimers();
  });

  it('keeps what the wheel shows in place while rows come in above', () => {
    const list = setup([200, 200, 200, 200, 200, 200]);
    list.scrollTo(450);
    list.mouse(3);
    const place = list.topOf(3);
    list.wheel(-100);
    list.sizes[0] = 500;
    list.frame();
    expect(list.topOf(3)).toBe(place + 100);
    list.stop();
  });

  it.each([
    ['on', 5, 5],
    ['off', 5, null],
    ['off', 95, null],
  ] as const)('lets the wheel leave the end with the mouse %s a row after the first %i px', (_, first, row) => {
    vi.useFakeTimers();
    const list = setup([200, 200, 200, 200, 200, 200]);
    list.mouse(5);
    // Nothing is under the mouse once the list scrolls, or still a row.
    document.elementFromPoint = () => (row === null ? null : list.scroller.querySelectorAll('.row')[row]!);
    list.startWheel(-500);
    for (const by of [first, 100, 200, 200]) {
      list.turn(by);
      vi.advanceTimersByTime(16);
    }
    expect(list.scroller.scrollTop).toBe(400);
    vi.advanceTimersByTime(1000);
    list.mouse(null);
    vi.advanceTimersByTime(1000);
    expect(list.scroller.scrollTop).toBe(400);
    list.stop();
    Reflect.deleteProperty(document, 'elementFromPoint');
    vi.useRealTimers();
  });

  it.each([['down', 1, 1000], ['up', -1, 1700]] as const)('does not stop the wheel %s as rows above change size', (_, direction, from) => {
    vi.useFakeTimers();
    const list = setup([400, 400, 400, 400, 400, 400]);
    list.scrollTo(from);
    const start = list.scroller.scrollTop;
    const place = list.topOf(4);
    list.startWheel(direction * 600);
    for (const size of [450, 500, 300]) {
      list.turn(200);
      list.sizes[0] = size;
      list.frame();
      vi.advanceTimersByTime(16);
    }
    expect(list.topOf(4)).toBe(place - direction * 600);
    // At rest it scrolls instead, without moving anything.
    vi.advanceTimersByTime(1000);
    expect(list.topOf(4)).toBe(place - direction * 600);
    expect(list.scroller.scrollTop).toBe(start + direction * 600 - 100);
    expect((list.scroller.firstElementChild as HTMLElement).style.marginTop).toBe('');
    list.stop();
    vi.useRealTimers();
  });

  it('does not hold for a finger', () => {
    const list = setup([200, 200, 200, 0]);
    list.mouse(2, 'touch');
    list.sizes[3] = 200;
    list.frame();
    expect(list.scroller.scrollTop).toBe(500);
    list.stop();
  });
});
