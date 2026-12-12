// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  formatMessageForSpeech,
  isTtsSupported,
  resetTtsForTests,
  speakMessage,
  speakingMessageKey,
  splitSpeechChunks,
  stopSpeaking,
  toggleSpeakMessage,
  ttsError,
} from '../../src/lib/tts';

class FakeUtterance {
  text: string;
  lang = '';
  voice: SpeechSynthesisVoice | null = null;
  onstart: (() => void) | null = null;
  onend: ((ev: any) => void) | null = null;
  onerror: ((ev: any) => void) | null = null;

  constructor(text: string) {
    this.text = text;
  }
}

describe('formatMessageForSpeech', () => {
  it('strips markdown syntax, fenced code blocks, and URLs cleanly', () => {
    const raw = [
      '### Deploy Status',
      'Ping **@alice** in #sharkfin about `v0.33.0`.',
      'See [release notes](https://example.com/release) or https://example.com/logs.',
      '```sh',
      'kubectl get pods',
      '```',
      '- All green',
    ].join('\n');

    expect(formatMessageForSpeech(raw)).toBe(
      'Deploy Status Ping alice in sharkfin about v0.33.0. See release notes or link. code block All green',
    );
  });
});

describe('splitSpeechChunks', () => {
  it('keeps short messages whole and splits long messages along sentence boundaries', () => {
    expect(splitSpeechChunks('Hello world.')).toEqual(['Hello world.']);

    const long =
      'First sentence finishes cleanly here. Second sentence adds a good bit more context so we cross the threshold cleanly. Third sentence wraps things up cleanly.';
    const chunks = splitSpeechChunks(long, 95);
    expect(chunks.length).toBeGreaterThanOrEqual(2);
    for (const chunk of chunks) {
      expect(chunk.length).toBeLessThanOrEqual(95);
    }
    expect(chunks.join(' ')).toBe(long);
  });

  it('falls back to word boundaries for unbroken long text', () => {
    const words = Array.from({ length: 40 }, (_, i) => `word${i}`).join(' ');
    const chunks = splitSpeechChunks(words, 60);
    expect(chunks.length).toBeGreaterThan(2);
    for (const chunk of chunks) {
      expect(chunk.length).toBeLessThanOrEqual(60);
    }
    expect(chunks.join(' ')).toBe(words);
  });
});

describe('Web Speech TTS playback controller', () => {
  let spoken: FakeUtterance[];
  let cancelSpy: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    resetTtsForTests();
    spoken = [];
    cancelSpy = vi.fn();

    vi.stubGlobal('SpeechSynthesisUtterance', FakeUtterance);
    vi.stubGlobal('speechSynthesis', {
      speak: vi.fn((utt: FakeUtterance) => {
        spoken.push(utt);
      }),
      cancel: cancelSpy,
      resume: vi.fn(),
      getVoices: vi.fn(() => [
        { default: true, lang: 'en-US', name: 'Default English' } as SpeechSynthesisVoice,
      ]),
    });
    Object.defineProperty(window, 'speechSynthesis', {
      configurable: true,
      value: (globalThis as any).speechSynthesis,
    });
  });

  afterEach(() => {
    resetTtsForTests();
    delete (window as any).speechSynthesis;
    vi.unstubAllGlobals();
  });

  it('speaks chunks sequentially, prevents stale onend races, and supports toggle stop', () => {
    expect(isTtsSupported()).toBe(true);

    const longBody = `${'Sentence one has plenty of text. '.repeat(7)}Sentence two finishes playback.`;
    speakMessage('sharkfin:10', longBody);

    expect(cancelSpy).toHaveBeenCalledTimes(1);
    expect(speakingMessageKey()).toBe('sharkfin:10');
    expect(spoken).toHaveLength(1);
    expect(spoken[0].voice?.name).toBe('Default English');

    // Finish chunk 1 -> queues chunk 2 automatically.
    const firstUtt = spoken[0];
    firstUtt.onend?.({});
    expect(spoken).toHaveLength(2);
    expect(speakingMessageKey()).toBe('sharkfin:10');

    // Switching to a second message cancels previous without letting stale onend clear new state.
    toggleSpeakMessage('sharkfin:11', 'Short follow-up message.');
    expect(cancelSpy).toHaveBeenCalledTimes(2);
    expect(speakingMessageKey()).toBe('sharkfin:11');
    expect(spoken).toHaveLength(3);

    // Trigger stale onend from earlier message's chunk -> ignored!
    firstUtt.onend?.({});
    expect(speakingMessageKey()).toBe('sharkfin:11');

    // Toggle same speaking message -> stops immediately.
    toggleSpeakMessage('sharkfin:11', 'Short follow-up message.');
    expect(cancelSpy).toHaveBeenCalledTimes(3);
    expect(speakingMessageKey()).toBeNull();

    // New message finishes naturally on final onend.
    speakMessage('sharkfin:12', 'Done.');
    expect(speakingMessageKey()).toBe('sharkfin:12');
    spoken[3].onend?.({});
    expect(speakingMessageKey()).toBeNull();

    stopSpeaking();
    expect(cancelSpy).toHaveBeenCalledTimes(5);
  });

  it('surfaces diagnostic ttsError if speech never starts with empty OS voices', () => {
    vi.useFakeTimers();
    try {
      (window.speechSynthesis.getVoices as ReturnType<typeof vi.fn>).mockReturnValue([]);
      speakMessage('sharkfin:14', 'Testing missing Linux voice');
      expect(speakingMessageKey()).toBe('sharkfin:14');

      vi.advanceTimersByTime(1600);
      expect(speakingMessageKey()).toBeNull();
      expect(ttsError()).toEqual({
        key: 'sharkfin:14',
        message: 'No browser speech voices available',
      });
    } finally {
      vi.useRealTimers();
    }
  });

  it('returns unsupported cleanly when speechSynthesis is unavailable', () => {
    delete (window as any).speechSynthesis;
    vi.stubGlobal('speechSynthesis', undefined);
    expect(isTtsSupported()).toBe(false);
    speakMessage('sharkfin:13', 'Should no-op');
    expect(speakingMessageKey()).toBeNull();
  });
});
