// SPDX-License-Identifier: Apache-2.0
// The server's `notify` on message.new decides the chime, Scope's sound bridge and the pop-up (#sharkfin#2275).
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import type { BroadcastMessage } from '@workfort/sharkfin-client';

const h = vi.hoisted(() => {
  const handlers = new Set<(data: unknown) => void>();
  return { handlers, level: 'all' };
});
vi.mock('../../src/client', () => ({
  getClient: () => ({
    on: (_: string, fn: (data: unknown) => void) => h.handlers.add(fn),
    off: (_: string, fn: (data: unknown) => void) => h.handlers.delete(fn),
  }),
}));
vi.mock('../../src/stores', () => ({
  currentUsername: () => 'kazw',
  getStores: () => ({ channels: { channels: () => [{ name: 'general', member: true, notifyLevel: h.level }] } }),
}));

import { popupTitle } from '../../src/lib/popup';
import { resetSoundStateForTests } from '../../src/lib/sound';
import { acquireSoundListener, resetSoundListener } from '../../src/lib/sound-listener';

const regular = { id: 1, channel: 'general', channelType: 'channel', from: 'bob', body: 'hi', sentAt: '' } as BroadcastMessage;
const mention = { ...regular, body: 'hi @kazw', mentions: ['kazw'] };
const team = { ...regular, body: 'hi @workfort-team', mentions: ['workfort-team'] };
const dm = { ...regular, channel: 'dm-1', channelType: 'dm' };
const alert = { ...regular, from: 'alerts', metadata: { source: 'alertmanager' } };

const w = window as unknown as { __WORKFORT_SOUNDS__?: unknown; AudioContext?: unknown };

describe('notify on message.new', () => {
  const play = vi.fn();
  let localChimes = 0;

  beforeEach(() => {
    h.level = 'all';
    localChimes = 0;
    play.mockClear();
    resetSoundStateForTests();
    const param = () => ({ setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {} });
    w.AudioContext = class {
      state = 'running';
      currentTime = 0;
      destination = {};
      createBiquadFilter() {
        localChimes++; // One per chime.
        return { frequency: param(), Q: param(), connect() {} };
      }
      createGain = () => ({ gain: param(), connect() {} });
      createOscillator = () => ({ frequency: param(), connect() {}, start() {}, stop() {} });
    };
    acquireSoundListener();
  });
  afterEach(() => {
    resetSoundListener();
    delete w.__WORKFORT_SOUNDS__;
    delete w.AudioContext;
  });

  /** What one message plays, on its own (no cooldown from the one before). */
  function sounds(msg: BroadcastMessage): { local: number; bridge: string[] } {
    resetSoundStateForTests();
    localChimes = 0;
    play.mockClear();
    delete w.__WORKFORT_SOUNDS__;
    for (const fn of h.handlers) fn(msg);
    const local = localChimes;
    resetSoundStateForTests();
    w.__WORKFORT_SOUNDS__ = { play };
    for (const fn of h.handlers) fn(msg);
    return { local, bridge: play.mock.calls.map((c) => c[1] as string) };
  }

  it('active plays the mention chime, also where the page cannot see why', () => {
    for (const msg of [mention, team, dm, alert]) {
      expect(sounds({ ...msg, notify: 'active' })).toEqual({ local: 1, bridge: ['urgent'] });
    }
  });

  it('critical plays the critical alarm and pops up, whatever the message', () => {
    for (const msg of [regular, mention, team, dm, alert]) {
      expect(sounds({ ...msg, notify: 'critical' })).toEqual({ local: 1, bridge: ['critical'] });
    }
    expect(popupTitle({ ...regular, notify: 'critical' }, 'kazw')).toBe('Critical alert in #general');
    expect(popupTitle({ ...mention, notify: 'critical' }, 'kazw')).toBe('bob mentioned you in #general');
    expect(popupTitle({ ...alert, notify: 'critical' }, 'kazw')).toBe('Alert in #general');
    expect(popupTitle({ ...dm, notify: 'critical' }, 'kazw')).toBe('DM from bob');
  });

  it('passive plays the message chime', () => {
    expect(sounds({ ...regular, notify: 'passive' })).toEqual({ local: 1, bridge: ['default'] });
  });

  it('none plays nothing, whatever the message', () => {
    for (const msg of [regular, mention, team, dm, alert]) {
      expect(sounds({ ...msg, notify: 'none' })).toEqual({ local: 0, bridge: [] });
    }
  });

  it('without notify (an older server), the channel level decides as before', () => {
    expect(sounds(regular)).toEqual({ local: 1, bridge: ['default'] });
    expect(sounds(mention)).toEqual({ local: 1, bridge: ['urgent'] });
    expect(sounds(dm)).toEqual({ local: 1, bridge: ['urgent'] });
    h.level = 'mentions';
    expect(sounds(regular)).toEqual({ local: 0, bridge: [] });
    expect(sounds(mention)).toEqual({ local: 1, bridge: ['urgent'] });
    h.level = 'none';
    expect(sounds(mention)).toEqual({ local: 0, bridge: [] });
  });

  it('only active messages pop up', () => {
    expect(popupTitle({ ...dm, notify: 'active' }, 'kazw')).toBe('DM from bob');
    expect(popupTitle({ ...mention, notify: 'active' }, 'kazw')).toBe('bob mentioned you in #general');
    expect(popupTitle({ ...team, notify: 'active' }, 'kazw')).toBe('bob mentioned you in #general');
    expect(popupTitle({ ...alert, notify: 'active' }, 'kazw')).toBe('Alert in #general');
    for (const notify of ['passive', 'none'] as const) {
      for (const msg of [regular, mention, team, dm, alert]) expect(popupTitle({ ...msg, notify }, 'kazw')).toBeNull();
    }
  });

  it('names the channel by its label', () => {
    expect(popupTitle({ ...mention, notify: 'active' }, 'kazw', 'Général')).toBe('bob mentioned you in #Général');
    expect(popupTitle({ ...alert, notify: 'active' }, 'kazw', 'Général')).toBe('Alert in #Général');
  });

  it('without notify, DMs and direct mentions pop up as before', () => {
    expect(popupTitle(dm, 'kazw')).toBe('DM from bob');
    expect(popupTitle(mention, 'kazw')).toBe('bob mentioned you in #general');
    for (const msg of [regular, team, alert]) expect(popupTitle(msg, 'kazw')).toBeNull();
    expect(popupTitle({ ...dm, from: 'kazw' }, 'kazw')).toBeNull();
    expect(popupTitle(dm, '')).toBeNull();
  });
});
