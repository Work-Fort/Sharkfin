import { afterEach, describe, expect, it, vi } from 'vitest';
import { watchBottomList } from '../../src/lib/bottom-list';

const VIEW = 300;

/** A list with a layout: jsdom has none. As in WebKit, it only scrolls to whole pixels. */
function setup(heights: number[]) {
  const scroller = document.createElement('div');
  const content = document.createElement('div');
  scroller.append(content);
  document.body.append(scroller);
  const sizes = [...heights];
  const rows = sizes.map(() => content.appendChild(Object.assign(document.createElement('div'), { className: 'row' })));
  const total = () => sizes.reduce((sum, h) => sum + h, 0);
  let top = 0;
  Object.defineProperties(scroller, {
    clientHeight: { get: () => VIEW },
    clientWidth: { get: () => 400 },
    scrollHeight: { get: () => Math.round(total()) },
    scrollTop: {
      get: () => top,
      set: (value: number) => {
        top = Math.max(0, Math.min(Math.trunc(value), Math.round(total()) - VIEW));
      },
    },
  });
  scroller.getBoundingClientRect = () => new DOMRect(0, 0, 400, VIEW);
  rows.forEach((row, i) => {
    row.getBoundingClientRect = () => new DOMRect(0, sizes.slice(0, i).reduce((sum, h) => sum + h, 0) - top, 400, sizes[i]);
  });
  const watch = watchBottomList(scroller, content, { rows: '.row', canLoadOlder: () => false, loadOlder: vi.fn() });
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
    topOf: (i: number) => rows[i]!.getBoundingClientRect().top,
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
});
