// SPDX-License-Identifier: Apache-2.0
// The message box while its draft changes on another device.
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import { fakePreferences } from '../helpers';

let prefs: ReturnType<typeof fakePreferences>;
let dispose: (() => void) | undefined;
let el: HTMLElement;
let setChannel: (name: string) => void;
let at = Date.now() + 60_000;

const settle = async () => {
  for (let i = 0; i < 3; i++) await new Promise((r) => setTimeout(r, 5));
  flush();
};
const text = () => (el.querySelector('void-compose-input') as HTMLElement & { value: string }).value;
const elsewhere = async (drafts: Record<string, string | null>) => {
  prefs.set({ drafts: Object.fromEntries(Object.entries(drafts).map(([c, t]) => [c, t === null ? null : { text: t, at: ++at }])) });
  await settle();
};
const type = async (value: string) => {
  const compose = el.querySelector('void-compose-input') as HTMLElement & { value: string };
  compose.value = value;
  compose.dispatchEvent(new CustomEvent('void-input', { detail: { value }, bubbles: true }));
  await settle();
};

beforeEach(async () => {
  vi.resetModules();
  prefs = fakePreferences({ drafts: { ops: { text: 'from the phone', at: 1 } } });
  window.__WORKFORT_PREFERENCES__ = prefs.bridge;
  const { InputBar } = await import('../../src/components/input-bar');
  el = document.body.appendChild(document.createElement('div'));
  const [channel, set] = createSignal('ops');
  setChannel = set;
  dispose = render(() => <InputBar channel={channel()} onSend={() => {}} />, el);
  await settle();
});
afterEach(() => {
  dispose?.();
  el.remove();
  delete window.__WORKFORT_PREFERENCES__;
});

it('starts with the draft and follows it, also when it is sent there', async () => {
  expect(text()).toBe('from the phone');
  await elsewhere({ ops: 'from the phone, more' });
  expect(text()).toBe('from the phone, more');
  await elsewhere({ dev: 'another channel' });
  expect(text()).toBe('from the phone, more');
  await elsewhere({ ops: null });
  expect(text()).toBe('');
  await elsewhere({ ops: 'again' });
  expect(text()).toBe('again');
});

it('never replaces what was typed here', async () => {
  await type('from the phone, and here');
  await elsewhere({ ops: 'something else' });
  expect(text()).toBe('from the phone, and here');
  await elsewhere({ ops: null });
  expect(text()).toBe('from the phone, and here');
});

it('shows the draft of the channel it changes to', async () => {
  await elsewhere({ dev: 'for dev' });
  setChannel('dev');
  await settle();
  expect(text()).toBe('for dev');
});
