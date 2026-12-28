// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { bodyMentionsUser, hasExplicitMentions } from './mentions';
import { patchPreferences, readPreferences, watchPreferences } from './preferences';
import type { BroadcastMessage, NotifyLevel } from '@workfort/sharkfin-client';

export type NotificationSoundKind = 'message' | 'mention' | 'critical';

const SOUND_STORAGE_KEY = 'sharkfin:sound';
/** Sharkfin's name in Scope's sound bridge. */
const SOUND_SERVICE = 'sharkfin';
const COOLDOWN_MS = 1200;
const MASTER_GAIN = 0.16;
const RESUME_GRACE_MS = 1500;

interface SoundChannelContext {
  currentUsername: string;
  member?: boolean;
  notifyLevel?: NotifyLevel;
}

/** Returns true when running inside the WorkFort Android shell (which owns mobile sound). */
export function isAndroidShell(): boolean {
  if (typeof window === 'undefined') return false;
  return Boolean((window as { WorkFortAndroid?: unknown }).WorkFortAndroid);
}

function readInitialSoundEnabled(): boolean {
  const { sound } = readPreferences();
  if (typeof sound === 'boolean') return sound;
  if (typeof localStorage === 'undefined' || typeof localStorage.getItem !== 'function') return true;
  try {
    const raw = localStorage.getItem(SOUND_STORAGE_KEY);
    if (raw === 'off' || raw === 'false' || raw === '0') return false;
    return true;
  } catch {
    return true;
  }
}

/**
 * The preference as of the last write. The signal is for the UI; a read of it lags a write until the next flush, so
 * toggling and playing read this instead.
 */
let enabledNow = readInitialSoundEnabled();
const [ownSoundEnabled, setSoundEnabledSignal] = createSignal<boolean>(enabledNow);
function setRawSoundEnabled(enabled: boolean): void {
  enabledNow = enabled;
  setSoundEnabledSignal(enabled);
}

/** Scope's mute for Sharkfin, for the UI; null when Scope doesn't keep one (standalone, an older Scope). */
const [appMuted, setAppMuted] = createSignal<boolean | null>(readAppMuted());

/**
 * Whether Sharkfin's sounds are on, for the UI. Where Scope keeps the setting its value wins, and Sharkfin's own
 * preference is neither used nor changed.
 */
export function soundEnabled(): boolean {
  const muted = appMuted();
  return muted === null ? ownSoundEnabled() : !muted;
}

/** {@link soundEnabled} as of now, for toggling and playing. */
function soundEnabledNow(): boolean {
  const muted = readAppMuted();
  return muted === null ? enabledNow : !muted;
}

/** Follows Sharkfin's mute in Scope until the returned release runs. Re-reads it on acquire. */
export function watchAppMuted(): () => void {
  setAppMuted(readAppMuted());
  return getMuteBridge()?.onMutedChange(SOUND_SERVICE, (muted) => setAppMuted(muted)) ?? (() => {});
}

// Toggled on another device, or the user switched to a fort with another preference.
watchPreferences(({ sound }) => {
  if (typeof sound === 'boolean' && sound !== enabledNow) setRawSoundEnabled(sound);
});

/**
 * Turns Sharkfin's notification sounds on or off: in Scope where it keeps the setting, else as Sharkfin's own
 * preference, saved in the host's preferences and localStorage.
 */
export function setSoundEnabled(enabled: boolean): void {
  const bridge = getMuteBridge();
  if (bridge) {
    bridge.setMuted(SOUND_SERVICE, !enabled);
    setAppMuted(readAppMuted());
    return;
  }
  setRawSoundEnabled(enabled);
  patchPreferences({ sound: enabled });
  if (typeof localStorage !== 'undefined' && typeof localStorage.setItem === 'function') {
    try {
      localStorage.setItem(SOUND_STORAGE_KEY, enabled ? 'on' : 'off');
    } catch {
      // Ignore storage access failures.
    }
  }
}

/**
 * Toggles notification sounds; plays a preview chime when enabling. Does
 * nothing while Scope has notifications muted: sound is managed in Scope then.
 */
export function toggleSound(): boolean {
  if (hostMutedNow) return soundEnabledNow();
  const next = !soundEnabledNow();
  setSoundEnabled(next);
  if (next) {
    playNotificationSound('mention', { force: true });
  }
  return next;
}

/**
 * True while Scope has notifications muted (its mute toggle or active quiet
 * hours): Scope sets `window.__WORKFORT_NOTIFICATIONS_MUTED__` to true. Read
 * at play time, so a change applies to the next chime. Unset (standalone, an
 * older Scope) means not muted.
 */
export function hostNotificationsMuted(): boolean {
  if (typeof window === 'undefined') return false;
  return (window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown }).__WORKFORT_NOTIFICATIONS_MUTED__ === true;
}

export const HOST_MUTED_EVENT = 'workfort:notifications-muted';

/** Scope's muted state as of the last write, for toggleSound (a read of the signal lags a write until the flush). */
let hostMutedNow = hostNotificationsMuted();
const [hostMuted, setHostMutedSignal] = createSignal<boolean>(hostMutedNow);
function setHostMuted(muted: boolean): void {
  hostMutedNow = muted;
  setHostMutedSignal(muted);
}

/**
 * Reactive copy of Scope's muted state for the UI (the Sound toggle). Kept in
 * step by {@link watchHostNotificationsMuted}; chimes still read the global at
 * play time through {@link hostNotificationsMuted}.
 */
export { hostMuted };

let hostMutedWatchers = 0;

function onHostMutedEvent(event: Event): void {
  const detail = (event as CustomEvent<{ muted?: unknown } | null>).detail;
  setHostMuted(detail && typeof detail.muted === 'boolean' ? detail.muted : hostNotificationsMuted());
}

/**
 * Follows Scope's `workfort:notifications-muted` window event while at least
 * one caller holds the returned release. Re-reads the global on acquire.
 */
export function watchHostNotificationsMuted(): () => void {
  if (typeof window === 'undefined') return () => {};
  setHostMuted(hostNotificationsMuted());
  if (hostMutedWatchers++ === 0) window.addEventListener(HOST_MUTED_EVENT, onHostMutedEvent);
  let released = false;
  return () => {
    if (released) return;
    released = true;
    if (--hostMutedWatchers === 0) window.removeEventListener(HOST_MUTED_EVENT, onHostMutedEvent);
  };
}

/**
 * Scope's host sound bridge. Scope installs a frozen `window.__WORKFORT_SOUNDS__`
 * whose `play(service, key)` plays the sound Sharkfin advertises under
 * `notification_sounds[key]` in its /ui/health manifest, applying per-app
 * overrides, mute/quiet hours and cooldown in one place (foreground and
 * background). Absent in standalone mode or on older Scope builds.
 */
export interface WorkFortSoundBridge {
  handlesBackground?: boolean;
  play?: (service: string, key: string) => unknown;
  /** Scope's per-app mute, per device; it excludes the global mute and quiet hours. Absent on older Scope builds. */
  isMuted?: (service: string) => boolean;
  setMuted?: (service: string, muted: boolean) => void;
  /** Reports changes only, not the current value. Returns an unsubscribe function. */
  onMutedChange?: (service: string, cb: (muted: boolean) => void) => () => void;
}

type MuteBridge = Required<Pick<WorkFortSoundBridge, 'isMuted' | 'setMuted' | 'onMutedChange'>>;

/** Returns Scope's sound bridge when it keeps a mute per app, else null. */
function getMuteBridge(): MuteBridge | null {
  if (typeof window === 'undefined') return null;
  const bridge = (window as { __WORKFORT_SOUNDS__?: WorkFortSoundBridge }).__WORKFORT_SOUNDS__;
  return typeof bridge?.setMuted === 'function' ? (bridge as MuteBridge) : null;
}

/** Whether Sharkfin is muted in Scope now; null when Scope doesn't keep a mute per app. */
function readAppMuted(): boolean | null {
  return getMuteBridge()?.isMuted(SOUND_SERVICE) ?? null;
}

/** Maps a chime kind to its ServiceManifest.notification_sounds key. */
const SOUND_KEYS: Record<NotificationSoundKind, string> = {
  message: 'default',
  mention: 'urgent',
  critical: 'critical',
};

/** A chime cuts the cooldown short after one of a lower rank. */
const SOUND_RANK: Record<NotificationSoundKind, number> = { message: 0, mention: 1, critical: 2 };

/** Returns Scope's sound bridge when it exposes a callable `play`, else null. */
function getSoundBridge(): (WorkFortSoundBridge & { play: (service: string, key: string) => unknown }) | null {
  if (typeof window === 'undefined') return null;
  const bridge = (window as { __WORKFORT_SOUNDS__?: unknown }).__WORKFORT_SOUNDS__;
  if (!bridge || typeof bridge !== 'object') return null;
  const play = (bridge as WorkFortSoundBridge).play;
  return typeof play === 'function' ? (bridge as WorkFortSoundBridge & { play: typeof play }) : null;
}

/**
 * Plays `kind` through Scope's bridge. Returns false (so the caller falls back
 * to local synthesis) only when there is no bridge or `play` throws
 * synchronously; async rejections are swallowed.
 */
function playViaBridge(kind: NotificationSoundKind): boolean {
  const bridge = getSoundBridge();
  if (!bridge) return false;
  try {
    const result = bridge.play(SOUND_SERVICE, SOUND_KEYS[kind]);
    if (result && typeof (result as PromiseLike<unknown>).then === 'function') {
      (result as PromiseLike<unknown>).then(undefined, () => {});
    }
    return true;
  } catch {
    return false;
  }
}

let sharedCtx: AudioContext | null = null;
let sharedPulseWave: PeriodicWave | null = null;
let lastPlayedAt = 0;
let lastPlayedKind: NotificationSoundKind | null = null;

function getAudioContextCtor(): typeof AudioContext | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    AudioContext?: typeof AudioContext;
    webkitAudioContext?: typeof AudioContext;
  };
  return w.AudioContext ?? w.webkitAudioContext ?? null;
}

/**
 * True when the context is paused and needs `resume()`. WebKit (Safari,
 * WebKitGTK) also reports a non-standard `'interrupted'` state, e.g. after the
 * window loses audio focus or the system sleeps.
 */
function needsResume(ctx: AudioContext): boolean {
  const state = ctx.state as string;
  return state === 'suspended' || state === 'interrupted';
}

function resumeContext(ctx: AudioContext): Promise<void> | null {
  if (!needsResume(ctx) || typeof ctx.resume !== 'function') return null;
  try {
    return ctx.resume().catch(() => {});
  } catch {
    return null;
  }
}

function getOrCreateAudioContext(): AudioContext | null {
  const Ctor = getAudioContextCtor();
  if (!Ctor) return null;
  if (!sharedCtx || sharedCtx.state === 'closed') {
    sharedCtx = new Ctor();
    sharedPulseWave = null;
  }
  return sharedCtx;
}

/**
 * Unlocks Web Audio on user gestures. The listeners stay attached until the
 * returned cleanup runs: WebKitGTK can move a running context back to
 * `'suspended'` or `'interrupted'`, and only a later gesture can resume it.
 * A gesture on an already-running context is a no-op.
 */
export function initSoundUnlock(): () => void {
  if (typeof window === 'undefined' || isAndroidShell()) {
    return () => {};
  }
  const unlock = () => {
    // Scope's bridge plays the sounds; a local context would only sit idle.
    if (getSoundBridge()) return;
    const ctx = getOrCreateAudioContext();
    if (ctx) void resumeContext(ctx);
  };
  window.addEventListener('pointerdown', unlock, { passive: true });
  window.addEventListener('keydown', unlock, { passive: true });
  return () => {
    window.removeEventListener('pointerdown', unlock);
    window.removeEventListener('keydown', unlock);
  };
}

function getPulseWave(ctx: AudioContext): PeriodicWave | null {
  if (sharedPulseWave) return sharedPulseWave;
  if (typeof ctx.createPeriodicWave !== 'function') return null;
  const harmonics = 16;
  const real = new Float32Array(harmonics + 1);
  const imag = new Float32Array(harmonics + 1);
  const duty = 0.25; // Classic NES 2A03 25% pulse duty cycle.
  for (let n = 1; n <= harmonics; n++) {
    const rolloff = Math.pow(0.92, n - 1);
    real[n] = ((2 / (n * Math.PI)) * Math.sin(2 * Math.PI * n * duty)) * rolloff;
    imag[n] = ((2 / (n * Math.PI)) * (1 - Math.cos(2 * Math.PI * n * duty))) * rolloff;
  }
  sharedPulseWave = ctx.createPeriodicWave(real, imag);
  return sharedPulseWave;
}

function scheduleTone(
  ctx: AudioContext,
  dest: AudioNode,
  opts: {
    wave: 'pulse' | 'triangle';
    startFreq: number;
    endFreq?: number;
    bendDuration?: number;
    startTime: number;
    duration: number;
    peakGain: number;
  },
): void {
  const osc = ctx.createOscillator();
  const gain = ctx.createGain();

  const pulseWave = opts.wave === 'pulse' ? getPulseWave(ctx) : null;
  if (pulseWave && typeof osc.setPeriodicWave === 'function') {
    osc.setPeriodicWave(pulseWave);
  } else {
    osc.type = opts.wave === 'pulse' ? 'square' : 'triangle';
  }

  osc.frequency.setValueAtTime(opts.startFreq, opts.startTime);
  if (opts.endFreq != null && opts.endFreq !== opts.startFreq) {
    const bendEnd = opts.startTime + Math.min(opts.bendDuration ?? opts.duration * 0.45, opts.duration);
    osc.frequency.exponentialRampToValueAtTime(opts.endFreq, bendEnd);
  }

  const attackEnd = opts.startTime + 0.008;
  const sustainPeak = Math.max(0.001, opts.peakGain);
  gain.gain.setValueAtTime(0.0001, opts.startTime);
  gain.gain.linearRampToValueAtTime(sustainPeak, attackEnd);
  gain.gain.exponentialRampToValueAtTime(0.0001, opts.startTime + opts.duration);

  osc.connect(gain);
  gain.connect(dest);
  osc.start(opts.startTime);
  osc.stop(opts.startTime + opts.duration + 0.01);
}

/** The brass alarm bell's partials: [frequency ratio, amplitude, decay rate per second]. */
const BELL_PARTIALS = [
  [1.0, 1.0, 14],
  [2.0, 0.65, 18],
  [2.76, 0.55, 22],
  [4.07, 0.38, 28],
  [5.43, 0.22, 35],
] as const;
const BELL_BASE_FREQ = 740;
const BELL_ATTACK = 0.002;
const BELL_STRIKE_SECONDS = 0.24;
/** 9 dB below the 'mention' chime's peak level, as in the WAVs, so the dense bell sounds about as loud. */
const BELL_GAIN = 0.7 * 10 ** (-9 / 20);

/** Schedules one hammer strike: decaying sine partials that all start in phase. */
function scheduleBellStrike(ctx: AudioContext, dest: AudioNode, startTime: number): void {
  const end = startTime + BELL_STRIKE_SECONDS;
  for (const [ratio, amp, decay] of BELL_PARTIALS) {
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    const level = (dt: number) => BELL_GAIN * amp * Math.exp(-dt * decay);

    osc.type = 'sine';
    osc.frequency.setValueAtTime(BELL_BASE_FREQ * ratio, startTime);
    gain.gain.setValueAtTime(0, startTime);
    gain.gain.linearRampToValueAtTime(level(BELL_ATTACK), startTime + BELL_ATTACK);
    gain.gain.exponentialRampToValueAtTime(level(BELL_STRIKE_SECONDS), end);

    osc.connect(gain);
    gain.connect(dest);
    osc.start(startTime);
    osc.stop(end);
  }
}

/**
 * Plays a notification chime: through Scope's sound bridge when present (no
 * local AudioContext, so no double chime), else by synthesizing it locally: a
 * D-Dorian 8-bit chiptune, or a brass alarm bell for 'critical'.
 */
export function playNotificationSound(
  kind: NotificationSoundKind,
  opts?: { force?: boolean },
): boolean {
  if (isAndroidShell()) return false;
  if (!opts?.force && (!soundEnabledNow() || hostNotificationsMuted())) return false;

  const nowMs = Date.now();
  if (!opts?.force) {
    const elapsed = nowMs - lastPlayedAt;
    if (elapsed < COOLDOWN_MS && !(lastPlayedKind && SOUND_RANK[kind] > SOUND_RANK[lastPlayedKind])) {
      return false;
    }
  }

  if (playViaBridge(kind)) {
    lastPlayedAt = nowMs;
    lastPlayedKind = kind;
    return true;
  }

  const ctx = getOrCreateAudioContext();
  if (!ctx) return false;

  if (ctx.state === 'running') {
    lastPlayedAt = nowMs;
    lastPlayedKind = kind;
    scheduleChime(ctx, kind);
    return true;
  }

  // Suspended or interrupted: tones scheduled now would sit in a frozen
  // timeline and burst out whenever the context next resumes. Schedule only
  // if the resume succeeds promptly; otherwise drop this chime.
  const pending = resumeContext(ctx);
  if (!pending) return false;
  lastPlayedAt = nowMs;
  lastPlayedKind = kind;
  void pending.then(() => {
    if (ctx.state === 'running' && Date.now() - nowMs <= RESUME_GRACE_MS) {
      scheduleChime(ctx, kind);
    }
  });
  return true;
}

function scheduleChime(ctx: AudioContext, kind: NotificationSoundKind): void {
  const t0 = ctx.currentTime + 0.01;
  const master = ctx.createGain();
  master.gain.setValueAtTime(MASTER_GAIN, t0);

  let dest: AudioNode = master;
  if (typeof ctx.createBiquadFilter === 'function') {
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    // Q is in dB for a lowpass; the bell's is 0.8 linear.
    const bell = kind === 'critical';
    filter.frequency.setValueAtTime(bell ? 4800 : 3400, t0);
    filter.Q.setValueAtTime(bell ? 20 * Math.log10(0.8) : 1.4, t0);
    filter.connect(master);
    dest = filter;
  }
  master.connect(ctx.destination);

  if (kind === 'message') {
    // Funky D-Dorian pickup blip: C5 -> D5 slide into A5 bounce + A4 triangle sub.
    scheduleTone(ctx, dest, {
      wave: 'pulse',
      startFreq: 523.25,
      endFreq: 587.33,
      bendDuration: 0.032,
      startTime: t0,
      duration: 0.06,
      peakGain: 0.6,
    });
    scheduleTone(ctx, dest, {
      wave: 'pulse',
      startFreq: 880.0,
      startTime: t0 + 0.068,
      duration: 0.115,
      peakGain: 0.72,
    });
    scheduleTone(ctx, dest, {
      wave: 'triangle',
      startFreq: 440.0,
      startTime: t0 + 0.068,
      duration: 0.125,
      peakGain: 0.55,
    });
    return;
  }

  if (kind === 'critical') {
    // A hammered brass alarm bell: two rings of seven rapid strikes.
    for (const ring of [0.02, 0.54]) {
      for (let k = 0; k < 7; k++) scheduleBellStrike(ctx, dest, t0 + ring + k * 0.052);
    }
    return;
  }

  // 'mention': upbeat Dm7 8-bit funk power-up (D5 + D4 bass -> F5 -> A5 -> B5->C6 shimmer + C5 tri).
  scheduleTone(ctx, dest, {
    wave: 'pulse',
    startFreq: 587.33,
    startTime: t0,
    duration: 0.055,
    peakGain: 0.65,
  });
  scheduleTone(ctx, dest, {
    wave: 'triangle',
    startFreq: 293.66,
    startTime: t0,
    duration: 0.11,
    peakGain: 0.7,
  });
  scheduleTone(ctx, dest, {
    wave: 'pulse',
    startFreq: 698.46,
    startTime: t0 + 0.058,
    duration: 0.055,
    peakGain: 0.72,
  });
  scheduleTone(ctx, dest, {
    wave: 'pulse',
    startFreq: 880.0,
    startTime: t0 + 0.116,
    duration: 0.055,
    peakGain: 0.78,
  });
  scheduleTone(ctx, dest, {
    wave: 'pulse',
    startFreq: 987.77,
    endFreq: 1046.5,
    bendDuration: 0.04,
    startTime: t0 + 0.174,
    duration: 0.145,
    peakGain: 0.85,
  });
  scheduleTone(ctx, dest, {
    wave: 'triangle',
    startFreq: 523.25,
    startTime: t0 + 0.174,
    duration: 0.15,
    peakGain: 0.6,
  });
}

/**
 * Classifies whether an incoming broadcast should play a chime. The server's
 * `notify` decides; without it (an older server) the channel's notify level does.
 */
export function shouldPlayMessageSound(
  msg: Pick<BroadcastMessage, 'from' | 'channelType' | 'mentions' | 'body' | 'notify'>,
  ctx: SoundChannelContext,
): NotificationSoundKind | null {
  const me = ctx.currentUsername;
  if (!me || msg.from === me) return null;

  if (msg.notify !== undefined) {
    if (msg.notify === 'critical') return 'critical';
    if (msg.notify === 'active') return 'mention';
    return msg.notify === 'passive' ? 'message' : null;
  }

  if (ctx.notifyLevel === 'none') return null;

  const isDM = msg.channelType === 'dm';
  const isMention =
    (Array.isArray(msg.mentions) && msg.mentions.includes(me)) ||
    (!hasExplicitMentions(msg) && bodyMentionsUser(msg.body ?? '', me));

  if (isDM || isMention) {
    return 'mention';
  }

  if (ctx.member && ctx.notifyLevel !== 'mentions') {
    return 'message';
  }

  return null;
}

/** Resets internal sound state for isolated unit tests. */
export function resetSoundStateForTests(): void {
  sharedCtx = null;
  sharedPulseWave = null;
  lastPlayedAt = 0;
  lastPlayedKind = null;
  setRawSoundEnabled(true);
  setHostMuted(false);
  setAppMuted(readAppMuted());
}
