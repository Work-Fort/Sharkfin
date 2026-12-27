// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, it, expect, vi } from 'vitest';

vi.mock('@voidable/model-viewer', () => ({}));
vi.mock('@voidable/theme/components/model-viewer.css', () => ({}));
import { modelPoster } from '../../src/lib/model-poster';

const still = new Blob(['still'], { type: 'image/webp' });

/** Stands in for <void-model-viewer>: fires `event` once it is in the page. */
function fakeViewer(event: string | null, toBlob?: () => Promise<Blob>) {
  const real = document.createElement.bind(document);
  const made: HTMLElement[] = [];
  vi.spyOn(document, 'createElement').mockImplementation(((name: string) => {
    if (name !== 'void-model-viewer') return real(name);
    const el = Object.assign(real('div'), { toBlob });
    made.push(el);
    if (event) setTimeout(() => el.dispatchEvent(new CustomEvent(event, { detail: { code: 'PARSE_FAILED', message: 'broken' } })));
    return el;
  }) as typeof document.createElement);
  return made;
}
const draw = (name = 'part.stl', signal = new AbortController().signal) => modelPoster(new Blob(['x']), name, signal);

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('modelPoster', () => {
  it('gives the picture and takes the viewer away', async () => {
    const made = fakeViewer('void-load', async () => still);
    expect(await draw()).toBe(still);
    expect(made).toHaveLength(1);
    expect(made[0]!.isConnected).toBe(false);
  });

  it('gives none for a damaged model, another file, or a viewer that makes no pictures', async () => {
    const made = fakeViewer('void-error', async () => still);
    expect(await draw()).toBeNull();
    expect(made[0]!.isConnected).toBe(false);
    expect(await draw('notes.txt')).toBeNull();
    expect(made).toHaveLength(1);
    vi.restoreAllMocks();
    const old = fakeViewer('void-load');
    expect(await draw()).toBeNull();
    expect(old[0]!.isConnected).toBe(false);
  });

  it('gives up on a slow model, and goes on with the next', async () => {
    vi.useFakeTimers();
    const made = fakeViewer(null, async () => still);
    const slow = draw();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(await slow).toBeNull();
    expect(made[0]!.isConnected).toBe(false);
    vi.restoreAllMocks();
    fakeViewer('void-load', async () => still);
    const next = draw();
    await vi.advanceTimersByTimeAsync(10);
    expect(await next).toBe(still);
  });

  it('waits longer for a STEP file, whose reader has to load first', async () => {
    vi.useFakeTimers();
    const made = fakeViewer(null, async () => still);
    const step = draw('part.stp');
    await vi.advanceTimersByTimeAsync(20_000);
    expect(made[0]!.isConnected).toBe(true);
    made[0]!.dispatchEvent(new CustomEvent('void-load'));
    expect(await step).toBe(still);

    const slow = draw('part.step');
    await vi.advanceTimersByTimeAsync(30_000);
    expect(await slow).toBeNull();
  });
});
