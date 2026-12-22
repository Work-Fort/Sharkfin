// Scope's sound bridge for the Scope mount tests: the per-app mute and the notifications Scope plays itself.
import type { Page } from '@playwright/test';

interface FakeScopeSounds {
  /** Sounds that played, as `service:key`. */
  played: string[];
  setCalls: [string, boolean][];
  subscribers: number;
  /** Changes an app's mute, as Scope's Settings > Notifications does. */
  settings(service: string, muted: boolean): void;
  /** A notification from an app's /notifications/subscribe stream, whose sound Scope plays. */
  notify(service: string): void;
}

type HostWindow = Window & { __scopeSounds: FakeScopeSounds };

/** Installs the bridge before the page loads. `appMute: false` is an older Scope, with `play` only. */
export async function installScopeSounds(page: Page, { appMute = true }: { appMute?: boolean } = {}) {
  await page.addInitScript((appMute) => {
    const muted = new Set<string>();
    const subscribers = new Set<{ service: string; cb: (muted: boolean) => void }>();
    const change = (service: string, value: boolean) => {
      if (muted.has(service) === value) return;
      if (value) muted.add(service);
      else muted.delete(service);
      for (const sub of [...subscribers]) if (sub.service === service) sub.cb(value);
    };
    const play = (service: string, key = 'default') => {
      if (!muted.has(service)) fake.played.push(`${service}:${key}`);
      return Promise.resolve(true);
    };
    const fake = {
      played: [] as string[],
      setCalls: [] as [string, boolean][],
      get subscribers() {
        return subscribers.size;
      },
      settings: change,
      notify: (service: string) => void play(service, 'background'),
    };
    const w = window as unknown as { __scopeSounds: unknown; __WORKFORT_SOUNDS__: unknown };
    w.__scopeSounds = fake;
    w.__WORKFORT_SOUNDS__ = Object.freeze({
      handlesBackground: true,
      play,
      ...(appMute && {
        isMuted: (service: string) => muted.has(service),
        setMuted: (service: string, value: boolean) => {
          fake.setCalls.push([service, value]);
          change(service, value);
        },
        onMutedChange: (service: string, cb: (muted: boolean) => void) => {
          const sub = { service, cb };
          subscribers.add(sub);
          return () => void subscribers.delete(sub);
        },
      }),
    });
  }, appMute);
}

export const scopeSounds = (page: Page) => ({
  played: () => page.evaluate(() => (window as unknown as HostWindow).__scopeSounds.played),
  setCalls: () => page.evaluate(() => (window as unknown as HostWindow).__scopeSounds.setCalls),
  subscribers: () => page.evaluate(() => (window as unknown as HostWindow).__scopeSounds.subscribers),
  settings: (service: string, muted: boolean) =>
    page.evaluate(([s, m]) => (window as unknown as HostWindow).__scopeSounds.settings(s, m), [service, muted] as const),
  notify: (service: string) =>
    page.evaluate((s) => (window as unknown as HostWindow).__scopeSounds.notify(s), service),
});
