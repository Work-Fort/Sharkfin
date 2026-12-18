// SPDX-License-Identifier: Apache-2.0
import { formatTimestampForSpeech } from './date';
import { splitTimestamps } from './timestamps';
import { createSignal } from 'solid-js';
import { getApiBaseUrl } from '../client';
import { activePrefixes, matchEntityCode, splitEntities } from './entities';
import { getCachedEntity } from '../stores/entities';

export interface TTSManifest {
  available: boolean;
  model?: string;
  voice?: string;
  tokenizer?: string;
  lexicon?: string;
  wasm?: string;
  wasm_js?: string;
  sample_rate?: number;
  version?: string;
}

type WorkerResponse =
  | { type: 'ready' }
  | { type: 'audio'; id: number; samples: Float32Array; sampleRate: number }
  | { type: 'error'; id?: number; message: string };

interface PendingSynthesis {
  resolve: (audio: { samples: Float32Array; sampleRate: number }) => void;
  reject: (err: Error) => void;
}

const [speakingMessageKey, setSpeakingSignal] = createSignal<string | null>(null);
/**
 * The key being spoken as of the last write. The signal is for the UI; a read of it lags a write until the next
 * flush, so the playback logic (toggleSpeakMessage) reads this instead.
 */
let speakingNow: string | null = null;
function setSpeakingMessageKey(next: string | null | ((cur: string | null) => string | null)): void {
  speakingNow = typeof next === 'function' ? next(speakingNow) : next;
  setSpeakingSignal(speakingNow);
}
const [ttsLoadingMessageKey, setTtsLoadingMessageKey] = createSignal<string | null>(null);
const [ttsError, setTtsError] = createSignal<{ key: string; message: string } | null>(null);

export { speakingMessageKey, ttsLoadingMessageKey, ttsError };

let playToken = 0;
let activeUtterances: SpeechSynthesisUtterance[] = [];
let unloadBound = false;
let errorClearTimer: ReturnType<typeof setTimeout> | undefined;
let startupTimer: ReturnType<typeof setTimeout> | undefined;

let cachedManifest: TTSManifest | null = null;
let manifestPromise: Promise<TTSManifest | null> | null = null;
let workerInstance: Worker | null = null;
let workerReadyPromise: Promise<void> | null = null;
let nextSynthId = 1;
const pendingSynth = new Map<number, PendingSynthesis>();

let audioContext: AudioContext | null = null;
let activeAudioSource: AudioBufferSourceNode | null = null;

function reportTtsError(key: string, message: string) {
  clearTimeout(errorClearTimer);
  setTtsError({ key, message });
  errorClearTimer = setTimeout(() => {
    setTtsError((cur) => (cur?.key === key ? null : cur));
  }, 5000);
}

function isWebSpeechSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    'speechSynthesis' in window &&
    window.speechSynthesis != null &&
    typeof window.speechSynthesis.speak === 'function' &&
    typeof window.speechSynthesis.cancel === 'function' &&
    typeof SpeechSynthesisUtterance !== 'undefined'
  );
}

function getAudioContextCtor(): typeof AudioContext | undefined {
  if (typeof window === 'undefined') return undefined;
  return (
    window.AudioContext ??
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  );
}

function isNeuralSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof Worker !== 'undefined' &&
    typeof fetch === 'function' &&
    typeof getAudioContextCtor() === 'function'
  );
}

/** Reports whether either self-hosted neural WASM TTS or browser Web Speech is available. */
export function isTtsSupported(): boolean {
  return isNeuralSupported() || isWebSpeechSupported();
}

/** An entity ID's cached title, or the ID itself: speech never fetches. */
function spokenEntity(id: string): string {
  return getCachedEntity(id)?.title ?? id;
}

/**
 * Rewrites prose timestamps as local time and entity IDs whose title is cached as that title, leaving
 * inline code as written unless it is exactly one entity ID.
 */
function localizeTimestampsForSpeech(text: string): string {
  const prefixes = activePrefixes();
  return text
    .split(/(`[^`]+`)/)
    .map((part, i) => {
      if (i % 2) {
        const id = matchEntityCode(part.slice(1, -1), prefixes);
        const title = id ? getCachedEntity(id)?.title : undefined;
        return title ?? part;
      }
      return splitEntities(part, prefixes)
        .map((seg) =>
          seg.type === 'entity'
            ? spokenEntity(seg.id)
            : splitTimestamps(seg.value, { markdown: true })
                .map((s) => (s.type === 'timestamp' ? formatTimestampForSpeech(s.value) : s.value))
                .join(''),
        )
        .join('');
    })
    .join('');
}

/** Strips markdown, code blocks, and raw URLs so spoken messages read naturally. */
export function formatMessageForSpeech(raw: string): string {
  if (!raw) return '';
  const prose = raw
    .replace(/```[\s\S]*?```/g, ' code block ')
    .replace(/~~~[\s\S]*?~~~/g, ' code block ');
  return localizeTimestampsForSpeech(prose)
    .replace(/`([^`]+)`/g, '$1')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/https?:\/\/[^\s<>)\]]*[^\s<>)\],.!?;:]/gi, 'link')
    .replace(/^\s{0,3}(#{1,6}|>+)\s+/gm, '')
    .replace(/^\s*([-*+]|\d+[.)])\s+/gm, '')
    .replace(/(\*\*|__|~~|\*|_)/g, '')
    .replace(/(^|[\s(\[{"'])[@#]([a-zA-Z0-9_-]+)/g, '$1$2')
    .replace(/\s+/g, ' ')
    .trim();
}

/** Splits spoken text into bounded chunks for low-latency synthesis and Web Speech limits. */
export function splitSpeechChunks(text: string, maxLen = 220): string[] {
  const cleaned = text.trim();
  if (!cleaned) return [];
  if (cleaned.length <= maxLen) return [cleaned];

  const chunks: string[] = [];
  let remaining = cleaned;

  while (remaining.length > maxLen) {
    const slice = remaining.slice(0, maxLen + 1);
    let splitAt = -1;

    // Prefer sentence or clause boundaries before falling back to spaces.
    for (const sep of ['. ', '! ', '? ', '; ', '\n']) {
      const idx = slice.lastIndexOf(sep);
      if (idx > maxLen * 0.35 && idx + 1 > splitAt) {
        splitAt = idx + 1;
      }
    }
    if (splitAt === -1) {
      for (const sep of [', ', ' — ']) {
        const idx = slice.lastIndexOf(sep);
        if (idx > maxLen * 0.35 && idx + sep.length > splitAt) {
          splitAt = idx + 1;
        }
      }
    }
    if (splitAt === -1) {
      const spaceIdx = slice.lastIndexOf(' ');
      splitAt = spaceIdx > 0 ? spaceIdx : maxLen;
    }

    const head = remaining.slice(0, splitAt).trim();
    if (head) chunks.push(head);
    remaining = remaining.slice(splitAt).trim();
  }

  if (remaining) chunks.push(remaining);
  return chunks;
}

function selectVoice(synth: SpeechSynthesis): SpeechSynthesisVoice | null {
  if (typeof synth.getVoices !== 'function') return null;
  const voices = synth.getVoices();
  if (!Array.isArray(voices) || voices.length === 0) return null;

  const lang = (typeof navigator !== 'undefined' && navigator.language ? navigator.language : 'en').toLowerCase();
  const baseLang = lang.split('-')[0];
  return (
    voices.find((v) => v.default && v.lang.toLowerCase().startsWith(baseLang)) ??
    voices.find((v) => v.lang.toLowerCase() === lang) ??
    voices.find((v) => v.lang.toLowerCase().startsWith(baseLang)) ??
    voices.find((v) => v.default) ??
    voices[0]
  );
}

function bindUnloadCleanup() {
  if (unloadBound || typeof window === 'undefined' || typeof window.addEventListener !== 'function') {
    return;
  }
  unloadBound = true;
  window.addEventListener('beforeunload', () => {
    stopSpeaking();
  });
}

function stopActiveAudioSource() {
  if (activeAudioSource) {
    try {
      activeAudioSource.onended = null;
      activeAudioSource.stop();
    } catch {
      // Ignore already-stopped nodes.
    }
    try {
      activeAudioSource.disconnect();
    } catch {
      // Ignore disconnect errors.
    }
    activeAudioSource = null;
  }
}

function unlockAudioContext(): AudioContext | null {
  const Ctor = getAudioContextCtor();
  if (!Ctor) return null;
  if (!audioContext) {
    audioContext = new Ctor();
  }
  if (audioContext.state === 'suspended' && typeof audioContext.resume === 'function') {
    void audioContext.resume().catch(() => {});
  }
  return audioContext;
}

function getTtsBasePath(): string {
  return `${getApiBaseUrl()}/tts`;
}

function resolveTtsBaseUrl(): string {
  const path = getTtsBasePath();
  if (typeof location !== 'undefined' && location.href) {
    return new URL(path, location.href).href;
  }
  return path;
}

async function loadManifest(): Promise<TTSManifest | null> {
  if (cachedManifest) return cachedManifest;
  if (manifestPromise) return manifestPromise;

  const url = `${getTtsBasePath()}/manifest.json`;
  manifestPromise = fetch(url, { cache: 'no-store' })
    .then(async (res) => {
      if (!res.ok) return null;
      const parsed = (await res.json()) as TTSManifest;
      cachedManifest = parsed;
      return parsed;
    })
    .catch(() => null)
    .finally(() => {
      manifestPromise = null;
    });

  return manifestPromise;
}

function rejectAllPending(err: Error) {
  for (const [, pending] of pendingSynth) {
    pending.reject(err);
  }
  pendingSynth.clear();
}

function ensureNeuralWorker(manifest: TTSManifest): Promise<void> {
  if (workerInstance && workerReadyPromise) {
    return workerReadyPromise;
  }

  workerReadyPromise = new Promise<void>((resolve, reject) => {
    let settled = false;
    const worker = new Worker(new URL('./tts-worker.ts', import.meta.url), { type: 'module' });
    workerInstance = worker;

    const failAll = (err: Error) => {
      if (workerInstance === worker) {
        workerInstance = null;
        workerReadyPromise = null;
      }
      rejectAllPending(err);
      if (!settled) {
        settled = true;
        reject(err);
      }
    };

    worker.addEventListener('message', (ev: MessageEvent<WorkerResponse>) => {
      const msg = ev.data;
      if (!msg) return;
      if (msg.type === 'ready') {
        if (!settled) {
          settled = true;
          resolve();
        }
        return;
      }
      if (msg.type === 'audio') {
        const pending = pendingSynth.get(msg.id);
        if (pending) {
          pendingSynth.delete(msg.id);
          pending.resolve({ samples: msg.samples, sampleRate: msg.sampleRate });
        }
        return;
      }
      if (msg.type === 'error') {
        const err = new Error(msg.message || 'Neural voice synthesis failed');
        if (msg.id != null) {
          const pending = pendingSynth.get(msg.id);
          if (pending) {
            pendingSynth.delete(msg.id);
            pending.reject(err);
            return;
          }
        }
        failAll(err);
      }
    });

    worker.addEventListener('error', (ev: Event) => {
      const msg = (ev as ErrorEvent).message || 'Voice worker failed to load';
      failAll(new Error(msg));
    });

    worker.postMessage({
      type: 'init',
      baseUrl: resolveTtsBaseUrl(),
      manifest,
    });
  });

  return workerReadyPromise;
}

function synthesizeChunk(text: string): Promise<{ samples: Float32Array; sampleRate: number }> {
  const worker = workerInstance;
  if (!worker) {
    return Promise.reject(new Error('Voice worker is not initialized'));
  }
  const id = nextSynthId++;
  return new Promise((resolve, reject) => {
    pendingSynth.set(id, { resolve, reject });
    worker.postMessage({ type: 'synthesize', id, text });
  });
}

function playAudioBuffer(
  ctx: AudioContext,
  samples: Float32Array,
  sampleRate: number,
  token: number,
): Promise<void> {
  if (samples.length === 0 || token !== playToken) {
    return Promise.resolve();
  }

  return new Promise<void>((resolve) => {
    const buffer = ctx.createBuffer(1, samples.length, sampleRate);
    buffer.getChannelData(0).set(samples);

    const source = ctx.createBufferSource();
    source.buffer = buffer;
    source.connect(ctx.destination);
    activeAudioSource = source;

    source.onended = () => {
      if (activeAudioSource === source) {
        activeAudioSource = null;
      }
      resolve();
    };
    source.start();
  });
}

function speakWebSpeechChunks(key: string, chunks: string[], token: number): void {
  if (!isWebSpeechSupported() || token !== playToken || chunks.length === 0) {
    return;
  }
  const synth = window.speechSynthesis;
  clearTimeout(startupTimer);
  activeUtterances = [];
  synth.cancel();
  setTtsLoadingMessageKey(null);
  setSpeakingMessageKey(key);

  const voice = selectVoice(synth);
  let index = 0;

  const speakNext = () => {
    if (token !== playToken) return;
    if (index >= chunks.length) {
      clearTimeout(startupTimer);
      activeUtterances = [];
      setSpeakingMessageKey((cur) => (cur === key ? null : cur));
      return;
    }

    const utt = new SpeechSynthesisUtterance(chunks[index]);
    if (voice) {
      utt.voice = voice;
      utt.lang = voice.lang;
    }
    // Keep strong reference on mobile Chromium until utterance finishes.
    activeUtterances.push(utt);

    let settled = false;
    if (index === 0) {
      startupTimer = setTimeout(() => {
        if (settled || token !== playToken) return;
        const voices = typeof synth.getVoices === 'function' ? synth.getVoices() : [];
        if (voices.length === 0) {
          stopSpeaking();
          reportTtsError(key, 'No browser speech voices available');
        }
      }, 1500);
    }

    utt.onstart = () => {
      settled = true;
      clearTimeout(startupTimer);
    };
    utt.onend = () => {
      settled = true;
      clearTimeout(startupTimer);
      if (token !== playToken) return;
      index += 1;
      speakNext();
    };
    utt.onerror = (ev: SpeechSynthesisErrorEvent) => {
      settled = true;
      clearTimeout(startupTimer);
      if (token !== playToken) return;
      if (ev?.error === 'canceled' || ev?.error === 'interrupted') {
        return;
      }
      activeUtterances = [];
      setSpeakingMessageKey((cur) => (cur === key ? null : cur));
      const detail = ev?.error ? `Speech unavailable (${ev.error})` : 'Speech playback failed';
      reportTtsError(key, detail);
    };

    synth.speak(utt);
    if (typeof synth.resume === 'function') {
      synth.resume();
    }
  };

  speakNext();
}

async function speakNeuralChunks(
  key: string,
  text: string,
  ctx: AudioContext,
  token: number,
): Promise<void> {
  const webSpeechChunks = splitSpeechChunks(text, 220);
  const neuralChunks = splitSpeechChunks(text, 380);
  try {
    const manifest = await loadManifest();
    if (token !== playToken) return;

    if (!manifest?.available) {
      setTtsLoadingMessageKey((cur) => (cur === key ? null : cur));
      if (isWebSpeechSupported()) {
        speakWebSpeechChunks(key, webSpeechChunks, token);
      } else {
        setSpeakingMessageKey((cur) => (cur === key ? null : cur));
        reportTtsError(key, 'Self-hosted voice model unavailable');
      }
      return;
    }

    await ensureNeuralWorker(manifest);
    if (token !== playToken) return;

    if (ctx.state === 'suspended' && typeof ctx.resume === 'function') {
      await ctx.resume().catch(() => {});
    }

    let nextAudioPromise: Promise<{ samples: Float32Array; sampleRate: number }> | null =
      synthesizeChunk(neuralChunks[0]);

    for (let i = 0; i < neuralChunks.length; i++) {
      if (token !== playToken || !nextAudioPromise) return;
      const audio = await nextAudioPromise;
      if (token !== playToken) return;

      setTtsLoadingMessageKey((cur) => (cur === key ? null : cur));
      nextAudioPromise = i + 1 < neuralChunks.length ? synthesizeChunk(neuralChunks[i + 1]) : null;

      await playAudioBuffer(ctx, audio.samples, audio.sampleRate, token);
      if (token !== playToken) return;
    }

    setTtsLoadingMessageKey((cur) => (cur === key ? null : cur));
    setSpeakingMessageKey((cur) => (cur === key ? null : cur));
  } catch (err) {
    if (token !== playToken) return;
    setTtsLoadingMessageKey((cur) => (cur === key ? null : cur));
    if (isWebSpeechSupported()) {
      speakWebSpeechChunks(key, webSpeechChunks, token);
      return;
    }
    setSpeakingMessageKey((cur) => (cur === key ? null : cur));
    const detail = err instanceof Error && err.message ? err.message : 'Voice playback failed';
    reportTtsError(key, detail);
  }
}

/** Cancels any active speech synthesis and resets playback state. */
export function stopSpeaking(): void {
  playToken += 1;
  clearTimeout(startupTimer);
  activeUtterances = [];
  stopActiveAudioSource();
  setTtsLoadingMessageKey(null);
  setSpeakingMessageKey(null);
  if (typeof window !== 'undefined' && window.speechSynthesis && typeof window.speechSynthesis.cancel === 'function') {
    window.speechSynthesis.cancel();
  }
}

/** Speaks the given message body via self-hosted Kokoro WASM TTS or browser Web Speech fallback. */
export function speakMessage(key: string, body: string): void {
  if (!isTtsSupported()) return;
  const text = formatMessageForSpeech(body);
  if (!text) return;

  bindUnloadCleanup();
  const token = ++playToken;
  clearTimeout(startupTimer);
  clearTimeout(errorClearTimer);
  setTtsError(null);
  activeUtterances = [];
  stopActiveAudioSource();

  // Fast-path synchronous Web Speech if neural TTS isn't supported or manifest already reported unavailable.
  const canNeural = isNeuralSupported() && cachedManifest?.available !== false;
  if (!canNeural) {
    setTtsLoadingMessageKey(null);
    speakWebSpeechChunks(key, splitSpeechChunks(text, 220), token);
    return;
  }

  if (typeof window !== 'undefined' && window.speechSynthesis && typeof window.speechSynthesis.cancel === 'function') {
    window.speechSynthesis.cancel();
  }

  const ctx = unlockAudioContext();
  if (!ctx) {
    setTtsLoadingMessageKey(null);
    speakWebSpeechChunks(key, splitSpeechChunks(text, 220), token);
    return;
  }

  setSpeakingMessageKey(key);
  setTtsLoadingMessageKey(key);
  void speakNeuralChunks(key, text, ctx, token);
}

/** Starts reading the message aloud, or stops/cancels if already loading or speaking. */
export function toggleSpeakMessage(key: string, body: string): void {
  if (speakingNow === key) {
    stopSpeaking();
    return;
  }
  speakMessage(key, body);
}

/** Clears TTS state, cached manifest, and worker handles between unit tests. */
export function resetTtsForTests(): void {
  playToken += 1;
  clearTimeout(startupTimer);
  clearTimeout(errorClearTimer);
  activeUtterances = [];
  stopActiveAudioSource();
  if (audioContext && typeof audioContext.close === 'function') {
    void audioContext.close().catch(() => {});
  }
  audioContext = null;
  if (workerInstance) {
    workerInstance.terminate();
  }
  workerInstance = null;
  workerReadyPromise = null;
  rejectAllPending(new Error('TTS reset'));
  nextSynthId = 1;
  cachedManifest = null;
  manifestPromise = null;
  setTtsLoadingMessageKey(null);
  setSpeakingMessageKey(null);
  setTtsError(null);
}
