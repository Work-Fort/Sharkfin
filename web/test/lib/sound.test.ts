// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import {
  isAndroidShell,
  playNotificationSound,
  resetSoundStateForTests,
  setSoundEnabled,
  shouldPlayMessageSound,
  soundEnabled,
  toggleSound,
} from '../../src/lib/sound';

interface CreatedOsc {
  type: OscillatorType;
  setPeriodicWave: ReturnType<typeof vi.fn>;
  frequency: {
    setValueAtTime: ReturnType<typeof vi.fn>;
    exponentialRampToValueAtTime: ReturnType<typeof vi.fn>;
  };
  connect: ReturnType<typeof vi.fn>;
  start: ReturnType<typeof vi.fn>;
  stop: ReturnType<typeof vi.fn>;
}

function createFakeAudioContext() {
  const oscillators: CreatedOsc[] = [];
  const gains: Array<{
    gain: {
      setValueAtTime: ReturnType<typeof vi.fn>;
      linearRampToValueAtTime: ReturnType<typeof vi.fn>;
      exponentialRampToValueAtTime: ReturnType<typeof vi.fn>;
    };
    connect: ReturnType<typeof vi.fn>;
  }> = [];

  class FakeAudioContext {
    state: AudioContextState = 'running';
    currentTime = 1.0;
    destination = {};
    resume = vi.fn().mockResolvedValue(undefined);
    createPeriodicWave = vi.fn((real: Float32Array, imag: Float32Array) => ({ real, imag }) as unknown as PeriodicWave);
    createBiquadFilter = vi.fn(() => ({
      type: 'lowpass',
      frequency: { setValueAtTime: vi.fn() },
      Q: { setValueAtTime: vi.fn() },
      connect: vi.fn(),
    }));
    createGain = vi.fn(() => {
      const node = {
        gain: {
          setValueAtTime: vi.fn(),
          linearRampToValueAtTime: vi.fn(),
          exponentialRampToValueAtTime: vi.fn(),
        },
        connect: vi.fn(),
      };
      gains.push(node);
      return node;
    });
    createOscillator = vi.fn(() => {
      const osc: CreatedOsc = {
        type: 'sine',
        setPeriodicWave: vi.fn(),
        frequency: {
          setValueAtTime: vi.fn(),
          exponentialRampToValueAtTime: vi.fn(),
        },
        connect: vi.fn(),
        start: vi.fn(),
        stop: vi.fn(),
      };
      oscillators.push(osc);
      return osc;
    });
  }

  return { FakeAudioContext, oscillators, gains };
}

describe('sound synthesizer & classifier', () => {
  const storageMap = new Map<string, string>();
  const mockStorage = {
    getItem: (k: string) => storageMap.get(k) ?? null,
    setItem: (k: string, v: string) => {
      storageMap.set(k, v);
    },
    removeItem: (k: string) => {
      storageMap.delete(k);
    },
  };

  beforeEach(() => {
    storageMap.clear();
    vi.stubGlobal('localStorage', mockStorage);
    resetSoundStateForTests();
    delete (window as { WorkFortAndroid?: unknown }).WorkFortAndroid;
    delete (window as { AudioContext?: unknown }).AudioContext;
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-12T05:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    delete (window as { WorkFortAndroid?: unknown }).WorkFortAndroid;
    delete (window as { AudioContext?: unknown }).AudioContext;
    storageMap.clear();
  });

  it('classifies messages according to mentions, DMs, membership, and notifyLevel', () => {
    // Ignores self-sent messages.
    expect(
      shouldPlayMessageSound(
        { from: 'kazw', channelType: 'channel', body: 'hi', mentions: ['kazw'] },
        { currentUsername: 'kazw', member: true, notifyLevel: 'all' },
      ),
    ).toBeNull();

    // DMs and explicit @mentions classify as 'mention'.
    expect(
      shouldPlayMessageSound(
        { from: 'alice', channelType: 'dm', body: 'ping' },
        { currentUsername: 'kazw', member: true },
      ),
    ).toBe('mention');
    expect(
      shouldPlayMessageSound(
        { from: 'alice', channelType: 'channel', body: 'hey @kazw check this', mentions: ['kazw'] },
        { currentUsername: 'kazw', member: false, notifyLevel: 'mentions' },
      ),
    ).toBe('mention');

    // Respects muted channel notifyLevel === 'none'.
    expect(
      shouldPlayMessageSound(
        { from: 'alice', channelType: 'channel', body: 'hey @kazw', mentions: ['kazw'] },
        { currentUsername: 'kazw', member: true, notifyLevel: 'none' },
      ),
    ).toBeNull();

    // Joined channel with 'all' plays 'message'; 'mentions' skips non-mentions; unjoined skips.
    expect(
      shouldPlayMessageSound(
        { from: 'alice', channelType: 'channel', body: 'status update' },
        { currentUsername: 'kazw', member: true, notifyLevel: 'all' },
      ),
    ).toBe('message');
    expect(
      shouldPlayMessageSound(
        { from: 'alice', channelType: 'channel', body: 'status update' },
        { currentUsername: 'kazw', member: true, notifyLevel: 'mentions' },
      ),
    ).toBeNull();
    expect(
      shouldPlayMessageSound(
        { from: 'alice', channelType: 'channel', body: 'status update' },
        { currentUsername: 'kazw', member: false },
      ),
    ).toBeNull();
  });

  it('schedules 8-bit chiptune oscillators and respects cooldown + mention override', () => {
    const { FakeAudioContext, oscillators } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    expect(playNotificationSound('message')).toBe(true);
    expect(oscillators).toHaveLength(3); // 2 pulse + 1 triangle sub
    expect(oscillators[0].setPeriodicWave).toHaveBeenCalledOnce();
    expect(oscillators[2].type).toBe('triangle');

    // Second regular message within 1200ms cooldown is throttled.
    vi.advanceTimersByTime(400);
    expect(playNotificationSound('message')).toBe(false);
    expect(oscillators).toHaveLength(3);

    // Mention can override an active 'message' cooldown.
    expect(playNotificationSound('mention')).toBe(true);
    expect(oscillators).toHaveLength(9); // +6 oscillators (4 pulse + 2 triangle bass/harmony)

    // Subsequent mention within cooldown is throttled until 1200ms elapses.
    expect(playNotificationSound('mention')).toBe(false);
    vi.advanceTimersByTime(1250);
    expect(playNotificationSound('mention')).toBe(true);
    expect(oscillators).toHaveLength(15);
  });

  it('suppresses sound on WorkFortAndroid and persists mute/unmute toggle with preview chime', () => {
    const { FakeAudioContext, oscillators } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    setSoundEnabled(false);
    expect(soundEnabled()).toBe(false);
    expect(localStorage.getItem('sharkfin:sound')).toBe('off');
    expect(playNotificationSound('message')).toBe(false);

    // Enabling via toggleSound plays a preview mention chime.
    expect(toggleSound()).toBe(true);
    expect(soundEnabled()).toBe(true);
    expect(localStorage.getItem('sharkfin:sound')).toBe('on');
    expect(oscillators.length).toBeGreaterThan(0);

    // Inside Android WebView, web playback stays completely muted even if forced.
    const countBeforeAndroid = oscillators.length;
    (window as { WorkFortAndroid?: unknown }).WorkFortAndroid = {};
    expect(isAndroidShell()).toBe(true);
    expect(playNotificationSound('mention', { force: true })).toBe(false);
    expect(oscillators).toHaveLength(countBeforeAndroid);
  });

  it('ignores body mentions when the sender supplied an explicit list', () => {
    const msg = { from: 'flow', channelType: 'channel', body: 'hey @kazw', mentionsExplicit: true };
    const ctx = { currentUsername: 'kazw', member: true, notifyLevel: 'mentions' as const };
    expect(shouldPlayMessageSound(msg, ctx)).toBeNull();
    expect(shouldPlayMessageSound({ ...msg, mentions: ['kazw'] }, ctx)).toBe('mention');
  });
});
