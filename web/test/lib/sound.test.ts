// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { flush } from 'solid-js';
import {
  initSoundUnlock,
  isAndroidShell,
  hostNotificationsMuted,
  playNotificationSound,
  resetSoundStateForTests,
  setSoundEnabled,
  shouldPlayMessageSound,
  soundEnabled,
  toggleSound,
  hostMuted,
  watchHostNotificationsMuted,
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

  const instances: FakeAudioContext[] = [];

  class FakeAudioContext {
    constructor() {
      instances.push(this);
    }
    state: AudioContextState | 'interrupted' = 'running';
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

  return { FakeAudioContext, oscillators, gains, instances };
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) await Promise.resolve();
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

  it('synthesizes critical as a hammered brass bell: two rings of seven strikes on a 740 Hz base', () => {
    const { FakeAudioContext, oscillators, gains, instances } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    expect(playNotificationSound('critical')).toBe(true);

    const ratios = [1, 2, 2.76, 4.07, 5.43];
    const t0 = 1.0 + 0.01; // currentTime + the scheduling lead
    const starts = [0.02, 0.54].flatMap((ring) => Array.from({ length: 7 }, (_, k) => t0 + ring + k * 0.052));
    expect(oscillators).toHaveLength(starts.length * ratios.length);
    oscillators.forEach((osc, i) => {
      const start = starts[Math.floor(i / ratios.length)];
      expect(osc.type).toBe('sine');
      expect(osc.setPeriodicWave).not.toHaveBeenCalled();
      expect(osc.frequency.setValueAtTime.mock.calls[0][0]).toBeCloseTo(740 * ratios[i % ratios.length], 6);
      expect(osc.start.mock.calls[0][0]).toBeCloseTo(start, 6);
      expect(osc.stop.mock.calls[0][0]).toBeCloseTo(start + 0.24, 6);
    });

    // The fundamental: a 2 ms attack, then exp(-14t) until the strike ends.
    const { gain } = gains[1]; // gains[0] is the master
    const [peak, attackEnd] = gain.linearRampToValueAtTime.mock.calls[0];
    const [tail, end] = gain.exponentialRampToValueAtTime.mock.calls[0];
    expect(attackEnd).toBeCloseTo(starts[0] + 0.002, 6);
    expect(end).toBeCloseTo(starts[0] + 0.24, 6);
    expect(tail / peak).toBeCloseTo(Math.exp(-14 * 0.238), 6);
    // 9 dB below a 0.7 peak, like critical.wav, to match urgent's loudness.
    expect(peak / Math.exp(-14 * 0.002)).toBeCloseTo(0.7 * 10 ** (-9 / 20), 6);

    // Web Audio's lowpass Q is in dB: a linear Q of 0.8 is about -1.94 dB.
    const filter = instances[0].createBiquadFilter.mock.results[0].value;
    expect(filter.frequency.setValueAtTime.mock.calls[0][0]).toBe(4800);
    expect(filter.Q.setValueAtTime.mock.calls[0][0]).toBeCloseTo(-1.938, 3);
  });

  it('suppresses sound on WorkFortAndroid and persists mute/unmute toggle with preview chime', () => {
    const { FakeAudioContext, oscillators } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    setSoundEnabled(false);
    flush();
    expect(soundEnabled()).toBe(false);
    expect(localStorage.getItem('sharkfin:sound')).toBe('off');
    expect(playNotificationSound('message')).toBe(false);

    // Enabling via toggleSound plays a preview mention chime.
    expect(toggleSound()).toBe(true);
    flush();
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

  it('toggles from the last write, also twice in one task before Solid flushes', () => {
    setSoundEnabled(false);
    expect(toggleSound()).toBe(true);
    expect(toggleSound()).toBe(false);
    expect(playNotificationSound('message')).toBe(false);
    flush();
    expect(soundEnabled()).toBe(false);
    expect(localStorage.getItem('sharkfin:sound')).toBe('off');
  });

  it('ignores body mentions when the sender supplied an explicit list', () => {
    const msg = { from: 'flow', channelType: 'channel', body: 'hey @kazw', mentionsExplicit: true };
    const ctx = { currentUsername: 'kazw', member: true, notifyLevel: 'mentions' as const };
    expect(shouldPlayMessageSound(msg, ctx)).toBeNull();
    expect(shouldPlayMessageSound({ ...msg, mentions: ['kazw'] }, ctx)).toBe('mention');
  });

  it('resumes an interrupted (WebKit) context and plays once it is running', async () => {
    const { FakeAudioContext, oscillators, instances } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    // Create the shared context, then simulate WebKitGTK interrupting it.
    expect(playNotificationSound('message', { force: true })).toBe(true);
    const ctx = instances[0];
    const playedWhileRunning = oscillators.length;
    ctx.state = 'interrupted';
    ctx.resume.mockImplementation(() =>
      Promise.resolve().then(() => {
        ctx.state = 'running';
      }),
    );

    expect(playNotificationSound('mention', { force: true })).toBe(true);
    expect(ctx.resume).toHaveBeenCalledTimes(1);
    // Nothing is scheduled into the frozen timeline before the resume settles.
    expect(oscillators).toHaveLength(playedWhileRunning);
    await flushMicrotasks();
    expect(oscillators.length).toBeGreaterThan(playedWhileRunning);
    expect(instances).toHaveLength(1);
  });

  it('drops the chime when a suspended context cannot resume (no gesture yet)', async () => {
    const { FakeAudioContext, oscillators, instances } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    expect(playNotificationSound('message', { force: true })).toBe(true);
    const ctx = instances[0];
    const before = oscillators.length;
    ctx.state = 'suspended';
    // Autoplay policy: resume() resolves but the context stays suspended.
    ctx.resume.mockResolvedValue(undefined);

    playNotificationSound('mention', { force: true });
    await flushMicrotasks();
    expect(ctx.resume).toHaveBeenCalledTimes(1);
    expect(oscillators).toHaveLength(before);
  });

  it('does not burn the cooldown when a paused context cannot be resumed', () => {
    const { FakeAudioContext, oscillators, instances } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    expect(playNotificationSound('message', { force: true })).toBe(true);
    const ctx = instances[0];
    vi.useFakeTimers();
    try {
      vi.setSystemTime(Date.now() + 10_000);
      ctx.state = 'suspended';
      ctx.resume.mockImplementation(() => {
        throw new Error('not allowed');
      });
      expect(playNotificationSound('message')).toBe(false);
      expect(ctx.resume).toHaveBeenCalledTimes(1);

      // Context recovers right away: the next chime must not be throttled.
      ctx.state = 'running';
      const before = oscillators.length;
      expect(playNotificationSound('message')).toBe(true);
      expect(oscillators.length).toBeGreaterThan(before);
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps gesture unlock listeners until cleanup so later suspensions recover', () => {
    const { FakeAudioContext, instances } = createFakeAudioContext();
    (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
      FakeAudioContext as unknown as typeof AudioContext;

    const cleanup = initSoundUnlock();
    window.dispatchEvent(new Event('pointerdown'));
    expect(instances).toHaveLength(1);
    const ctx = instances[0];

    // Running context: a gesture is a no-op.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a' }));
    expect(ctx.resume).not.toHaveBeenCalled();

    ctx.state = 'interrupted';
    window.dispatchEvent(new Event('pointerdown'));
    expect(ctx.resume).toHaveBeenCalledTimes(1);

    ctx.state = 'suspended';
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a' }));
    expect(ctx.resume).toHaveBeenCalledTimes(2);

    cleanup();
    window.dispatchEvent(new Event('pointerdown'));
    expect(ctx.resume).toHaveBeenCalledTimes(2);
    expect(instances).toHaveLength(1);
  });

  describe('Scope sound bridge (window.__WORKFORT_SOUNDS__)', () => {
    type Bridge = { handlesBackground?: boolean; play?: (service: string, key: string) => unknown };
    const setBridge = (bridge: Bridge | undefined) => {
      if (bridge === undefined) delete (window as { __WORKFORT_SOUNDS__?: unknown }).__WORKFORT_SOUNDS__;
      else (window as { __WORKFORT_SOUNDS__?: unknown }).__WORKFORT_SOUNDS__ = bridge;
    };
    let fake: ReturnType<typeof createFakeAudioContext>;

    beforeEach(() => {
      fake = createFakeAudioContext();
      (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
        fake.FakeAudioContext as unknown as typeof AudioContext;
    });

    afterEach(() => {
      setBridge(undefined);
      delete (window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown }).__WORKFORT_NOTIFICATIONS_MUTED__;
    });

    it("delegates 'message' as 'default' and 'mention' as 'urgent' without creating an AudioContext", () => {
      const play = vi.fn();
      setBridge({ handlesBackground: true, play });

      expect(playNotificationSound('message')).toBe(true);
      expect(play).toHaveBeenLastCalledWith('sharkfin', 'default');
      expect(playNotificationSound('mention')).toBe(true);
      expect(play).toHaveBeenLastCalledWith('sharkfin', 'urgent');
      expect(play).toHaveBeenCalledTimes(2);
      expect(fake.instances).toHaveLength(0);
      expect(fake.oscillators).toHaveLength(0);
    });

    it('keeps cooldown (mention overrides a recent message) and force bypasses it', () => {
      const play = vi.fn();
      setBridge({ play });

      expect(playNotificationSound('message')).toBe(true);
      vi.advanceTimersByTime(400);
      expect(playNotificationSound('message')).toBe(false);
      expect(playNotificationSound('mention')).toBe(true);
      expect(playNotificationSound('mention')).toBe(false);
      expect(playNotificationSound('mention', { force: true })).toBe(true);
      expect(play.mock.calls).toEqual([
        ['sharkfin', 'default'],
        ['sharkfin', 'urgent'],
        ['sharkfin', 'urgent'],
      ]);
      vi.advanceTimersByTime(1250);
      expect(playNotificationSound('message')).toBe(true);
      expect(play).toHaveBeenCalledTimes(4);
    });

    it('plays critical over any recent chime, but not over itself', () => {
      const play = vi.fn();
      setBridge({ play });
      expect(playNotificationSound('mention')).toBe(true);
      expect(playNotificationSound('critical')).toBe(true);
      expect(playNotificationSound('critical')).toBe(false);
      expect(playNotificationSound('mention')).toBe(false);
      expect(play.mock.calls).toEqual([
        ['sharkfin', 'urgent'],
        ['sharkfin', 'critical'],
      ]);
    });

    it('honors Scope mute, the Sharkfin toggle and the Android shell before delegating', () => {
      const play = vi.fn();
      setBridge({ play });

      (window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown }).__WORKFORT_NOTIFICATIONS_MUTED__ = true;
      expect(playNotificationSound('mention')).toBe(false);
      delete (window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown }).__WORKFORT_NOTIFICATIONS_MUTED__;

      setSoundEnabled(false);
      expect(playNotificationSound('mention')).toBe(false);
      expect(playNotificationSound('mention', { force: true })).toBe(true);
      expect(play).toHaveBeenCalledTimes(1);
      setSoundEnabled(true);

      (window as { WorkFortAndroid?: unknown }).WorkFortAndroid = {};
      expect(playNotificationSound('mention', { force: true })).toBe(false);
      expect(play).toHaveBeenCalledTimes(1);
      expect(fake.instances).toHaveLength(0);
    });

    it('falls back to local Web Audio when the bridge throws synchronously', () => {
      const play = vi.fn(() => {
        throw new Error('bridge broken');
      });
      setBridge({ play });

      expect(playNotificationSound('message')).toBe(true);
      expect(play).toHaveBeenCalledOnce();
      expect(fake.instances).toHaveLength(1);
      expect(fake.oscillators).toHaveLength(3);
    });

    it('swallows async bridge rejections (no unhandled rejection, no local chime)', async () => {
      const unhandled = vi.fn();
      process.on('unhandledRejection', unhandled);
      try {
        const play = vi.fn(() => Promise.reject(new Error('NotAllowedError')));
        setBridge({ play });
        expect(playNotificationSound('mention')).toBe(true);
        await flushMicrotasks();
        expect(unhandled).not.toHaveBeenCalled();
        expect(fake.instances).toHaveLength(0);
      } finally {
        process.off('unhandledRejection', unhandled);
      }
    });

    it('ignores a bridge without a callable play and synthesizes locally', () => {
      setBridge({ handlesBackground: true });
      expect(playNotificationSound('mention')).toBe(true);
      expect(fake.oscillators).toHaveLength(6);
    });

    it('initSoundUnlock does not create or resume a local AudioContext while the bridge is present', () => {
      setBridge({ play: vi.fn() });
      const cleanup = initSoundUnlock();
      window.dispatchEvent(new Event('pointerdown'));
      window.dispatchEvent(new Event('keydown'));
      expect(fake.instances).toHaveLength(0);
      cleanup();

      setBridge(undefined);
      const cleanup2 = initSoundUnlock();
      window.dispatchEvent(new Event('pointerdown'));
      expect(fake.instances).toHaveLength(1);
      cleanup2();
    });
  });

  describe('Scope muting notifications (window.__WORKFORT_NOTIFICATIONS_MUTED__)', () => {
    const setMuted = (value: unknown) => {
      (window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown }).__WORKFORT_NOTIFICATIONS_MUTED__ = value;
    };

    function installAudio() {
      const fake = createFakeAudioContext();
      (window as unknown as { AudioContext: typeof AudioContext }).AudioContext =
        fake.FakeAudioContext as unknown as typeof AudioContext;
      return fake;
    }

    afterEach(() => {
      delete (window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown }).__WORKFORT_NOTIFICATIONS_MUTED__;
    });

    it('plays nothing for messages or mentions while muted', () => {
      const { oscillators } = installAudio();
      setMuted(true);
      expect(hostNotificationsMuted()).toBe(true);
      expect(playNotificationSound('message')).toBe(false);
      vi.advanceTimersByTime(1300);
      expect(playNotificationSound('mention')).toBe(false);
      expect(oscillators).toHaveLength(0);
    });

    it('plays when the global is false', () => {
      const { oscillators } = installAudio();
      setMuted(false);
      expect(playNotificationSound('message')).toBe(true);
      vi.advanceTimersByTime(1300);
      expect(playNotificationSound('mention')).toBe(true);
      expect(oscillators).toHaveLength(9);
    });

    it('plays as before when the global is unset (standalone, older Scope) or not exactly true', () => {
      const { oscillators } = installAudio();
      expect(hostNotificationsMuted()).toBe(false);
      expect(playNotificationSound('message')).toBe(true);
      vi.advanceTimersByTime(1300);
      setMuted('true');
      expect(playNotificationSound('mention')).toBe(true);
      expect(oscillators).toHaveLength(9);
    });

    it('stays silent when Sharkfin\'s own sound toggle is off, even if Scope is not muted', () => {
      const { oscillators } = installAudio();
      setMuted(false);
      setSoundEnabled(false);
      expect(playNotificationSound('mention')).toBe(false);
      expect(oscillators).toHaveLength(0);
    });

    it('reads the global at play time, so setting it at runtime applies to the next message', () => {
      const { oscillators } = installAudio();
      expect(playNotificationSound('message')).toBe(true);
      expect(oscillators).toHaveLength(3);
      vi.advanceTimersByTime(1300);
      setMuted(true);
      expect(playNotificationSound('mention')).toBe(false);
      expect(oscillators).toHaveLength(3);
      setMuted(false);
      expect(playNotificationSound('mention')).toBe(true);
      expect(oscillators).toHaveLength(9);
    });

    it('toggling does nothing while Scope is muted: no change, no preview chime, storage untouched', () => {
      const { oscillators } = installAudio();
      setSoundEnabled(false);
      setMuted(true);
      const release = watchHostNotificationsMuted();
      try {
        flush();
        expect(hostMuted()).toBe(true);
        expect(toggleSound()).toBe(false);
        flush();
        expect(soundEnabled()).toBe(false);
        expect(localStorage.getItem('sharkfin:sound')).toBe('off');
        expect(oscillators).toHaveLength(0);
      } finally {
        release();
      }
    });

    it('follows the workfort:notifications-muted event while watched, and stops after release', () => {
      setMuted(true);
      const release = watchHostNotificationsMuted();
      flush();
      expect(hostMuted()).toBe(true);

      setMuted(false);
      window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted: false } }));
      expect(hostMuted()).toBe(false);

      setMuted(true);
      window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted: true } }));
      expect(hostMuted()).toBe(true);

      release();
      window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted: false } }));
      expect(hostMuted()).toBe(true);
    });

    it('keeps listening until the last watcher releases', () => {
      const a = watchHostNotificationsMuted();
      const b = watchHostNotificationsMuted();
      a();
      a();
      window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted: true } }));
      expect(hostMuted()).toBe(true);
      b();
      window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted: false } }));
      expect(hostMuted()).toBe(true);
    });

    it('toggles again with the preview chime once Scope unmutes', () => {
      const { oscillators } = installAudio();
      setSoundEnabled(false);
      setMuted(true);
      const release = watchHostNotificationsMuted();
      try {
        setMuted(false);
        window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted: false } }));
        expect(toggleSound()).toBe(true);
        expect(localStorage.getItem('sharkfin:sound')).toBe('on');
        expect(oscillators.length).toBeGreaterThan(0);
      } finally {
        release();
      }
    });
  });
});

describe('shouldPlayMessageSound scoped packages', () => {
  const ctx = { currentUsername: 'workfort', member: true, notifyLevel: 'mentions' as const };
  it('does not chime for scoped package paths', () => {
    expect(shouldPlayMessageSound({ from: 'alice', channelType: 'channel', body: 'update @workfort/auth' }, ctx)).toBeNull();
  });
  it('chimes for real and mixed mentions', () => {
    expect(shouldPlayMessageSound({ from: 'alice', channelType: 'channel', body: 'ping @workfort, thanks' }, ctx)).toBe('mention');
    expect(
      shouldPlayMessageSound({ from: 'alice', channelType: 'channel', body: 'update @workfort/auth, @workfort' }, ctx),
    ).toBe('mention');
  });
});
