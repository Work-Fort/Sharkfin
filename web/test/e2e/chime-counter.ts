// Counts notification chimes without playing them.
import type { Page } from '@playwright/test';

/**
 * Replaces Web Audio with a silent fake that counts chimes: every chime builds
 * exactly one lowpass filter, so `window.__chimes` is the number played.
 */
export async function installChimeCounter(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { __chimes: number; AudioContext: unknown; webkitAudioContext: unknown };
    w.__chimes = 0;
    const param = () => ({
      setValueAtTime() {},
      linearRampToValueAtTime() {},
      exponentialRampToValueAtTime() {},
    });
    const node = () => ({ connect() {} });
    class FakeAudioContext {
      state = 'running';
      currentTime = 0;
      destination = {};
      resume() {
        return Promise.resolve();
      }
      createPeriodicWave() {
        return {};
      }
      createBiquadFilter() {
        w.__chimes++;
        return { ...node(), type: 'lowpass', frequency: param(), Q: param() };
      }
      createGain() {
        return { ...node(), gain: param() };
      }
      createOscillator() {
        return { ...node(), type: 'sine', frequency: param(), setPeriodicWave() {}, start() {}, stop() {} };
      }
    }
    w.AudioContext = FakeAudioContext;
    w.webkitAudioContext = FakeAudioContext;
  });
}

/** The number of chimes played since the page loaded. */
export const chimes = (page: Page) => page.evaluate(() => (window as unknown as { __chimes: number }).__chimes);
