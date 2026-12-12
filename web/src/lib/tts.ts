// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';

const [speakingMessageKey, setSpeakingMessageKey] = createSignal<string | null>(null);
const [ttsError, setTtsError] = createSignal<{ key: string; message: string } | null>(null);

export { speakingMessageKey, ttsError };

let playToken = 0;
let activeUtterances: SpeechSynthesisUtterance[] = [];
let unloadBound = false;
let errorClearTimer: ReturnType<typeof setTimeout> | undefined;
let startupTimer: ReturnType<typeof setTimeout> | undefined;

function reportTtsError(key: string, message: string) {
  clearTimeout(errorClearTimer);
  setTtsError({ key, message });
  errorClearTimer = setTimeout(() => {
    setTtsError((cur) => (cur?.key === key ? null : cur));
  }, 5000);
}

/** Reports whether browser Web Speech synthesis is available in this runtime. */
export function isTtsSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    'speechSynthesis' in window &&
    window.speechSynthesis != null &&
    typeof window.speechSynthesis.speak === 'function' &&
    typeof window.speechSynthesis.cancel === 'function' &&
    typeof SpeechSynthesisUtterance !== 'undefined'
  );
}

/** Strips markdown, code blocks, and raw URLs so spoken messages read naturally. */
export function formatMessageForSpeech(raw: string): string {
  if (!raw) return '';
  return raw
    .replace(/```[\s\S]*?```/g, ' code block ')
    .replace(/~~~[\s\S]*?~~~/g, ' code block ')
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

/** Splits spoken text into bounded chunks to avoid browser single-utterance cutoffs. */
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

/** Cancels any active speech synthesis and resets playback state. */
export function stopSpeaking(): void {
  playToken += 1;
  clearTimeout(startupTimer);
  activeUtterances = [];
  setSpeakingMessageKey(null);
  if (typeof window !== 'undefined' && window.speechSynthesis && typeof window.speechSynthesis.cancel === 'function') {
    window.speechSynthesis.cancel();
  }
}

/** Speaks the given message body chunk-by-chunk via the browser Web Speech API. */
export function speakMessage(key: string, body: string): void {
  if (!isTtsSupported()) return;
  const text = formatMessageForSpeech(body);
  const chunks = splitSpeechChunks(text);
  if (chunks.length === 0) return;

  bindUnloadCleanup();
  const synth = window.speechSynthesis;
  const token = ++playToken;
  clearTimeout(startupTimer);
  clearTimeout(errorClearTimer);
  setTtsError(null);
  activeUtterances = [];
  synth.cancel();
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

/** Starts reading the message aloud, or stops if it is already speaking. */
export function toggleSpeakMessage(key: string, body: string): void {
  if (speakingMessageKey() === key) {
    stopSpeaking();
    return;
  }
  speakMessage(key, body);
}

/** Clears TTS state between unit tests. */
export function resetTtsForTests(): void {
  playToken += 1;
  clearTimeout(startupTimer);
  clearTimeout(errorClearTimer);
  activeUtterances = [];
  setSpeakingMessageKey(null);
  setTtsError(null);
}
