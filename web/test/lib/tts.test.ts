// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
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
  ttsLoadingMessageKey,
} from '../../src/lib/tts';
import { formatTimestampForSpeech } from '../../src/lib/date';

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
    flush();
    expect(speakingMessageKey()).toBe('sharkfin:10');
    expect(spoken).toHaveLength(1);
    expect(spoken[0].voice?.name).toBe('Default English');

    // Finish chunk 1 -> queues chunk 2 automatically.
    const firstUtt = spoken[0];
    firstUtt.onend?.({});
    expect(spoken).toHaveLength(2);
    flush();
    expect(speakingMessageKey()).toBe('sharkfin:10');

    // Switching to a second message cancels previous without letting stale onend clear new state.
    toggleSpeakMessage('sharkfin:11', 'Short follow-up message.');
    expect(cancelSpy).toHaveBeenCalledTimes(2);
    flush();
    expect(speakingMessageKey()).toBe('sharkfin:11');
    expect(spoken).toHaveLength(3);

    // Trigger stale onend from earlier message's chunk -> ignored!
    firstUtt.onend?.({});
    flush();
    expect(speakingMessageKey()).toBe('sharkfin:11');

    // Toggle same speaking message -> stops immediately.
    toggleSpeakMessage('sharkfin:11', 'Short follow-up message.');
    expect(cancelSpy).toHaveBeenCalledTimes(3);
    flush();
    expect(speakingMessageKey()).toBeNull();

    // New message finishes naturally on final onend.
    speakMessage('sharkfin:12', 'Done.');
    flush();
    expect(speakingMessageKey()).toBe('sharkfin:12');
    spoken[3].onend?.({});
    flush();
    expect(speakingMessageKey()).toBeNull();

    stopSpeaking();
    expect(cancelSpy).toHaveBeenCalledTimes(5);
  });

  it('surfaces diagnostic ttsError if speech never starts with empty OS voices', () => {
    vi.useFakeTimers();
    try {
      (window.speechSynthesis.getVoices as ReturnType<typeof vi.fn>).mockReturnValue([]);
      speakMessage('sharkfin:14', 'Testing missing Linux voice');
      flush();
      expect(speakingMessageKey()).toBe('sharkfin:14');

      vi.advanceTimersByTime(1600);
      flush();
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
    flush();
    expect(speakingMessageKey()).toBeNull();
  });
});

describe('Self-hosted Kokoro WASM neural TTS controller', () => {
  class MockWorker {
    static instances: MockWorker[] = [];
    listeners = new Map<string, Set<(ev: any) => void>>();
    posted: any[] = [];
    terminated = false;

    constructor() {
      MockWorker.instances.push(this);
    }

    addEventListener(type: string, cb: (ev: any) => void) {
      if (!this.listeners.has(type)) this.listeners.set(type, new Set());
      this.listeners.get(type)!.add(cb);
    }

    postMessage(msg: any) {
      this.posted.push(msg);
    }

    emit(type: string, payload: any) {
      for (const cb of this.listeners.get(type) ?? []) {
        cb(type === 'message' ? { data: payload } : payload);
      }
    }

    terminate() {
      this.terminated = true;
    }
  }

  let createdSources: Array<{ stop: ReturnType<typeof vi.fn>; start: ReturnType<typeof vi.fn>; onended: (() => void) | null }>;
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    resetTtsForTests();
    MockWorker.instances = [];
    createdSources = [];
    fetchMock = vi.fn();

    class MockAudioContext {
      state = 'suspended';
      destination = {};
      resume = vi.fn(async () => {
        this.state = 'running';
      });
      close = vi.fn(async () => {});
      createBuffer = vi.fn((_ch: number, len: number) => ({
        length: len,
        getChannelData: () => new Float32Array(len),
      }));
      createBufferSource = vi.fn(() => {
        const src = {
          buffer: null as any,
          onended: null as (() => void) | null,
          connect: vi.fn(),
          disconnect: vi.fn(),
          start: vi.fn(),
          stop: vi.fn(),
        };
        createdSources.push(src);
        return src;
      });
    }

    vi.stubGlobal('Worker', MockWorker);
    vi.stubGlobal('fetch', fetchMock);
    vi.stubGlobal('AudioContext', MockAudioContext);
    Object.defineProperty(window, 'AudioContext', {
      configurable: true,
      value: MockAudioContext,
    });
  });

  afterEach(() => {
    resetTtsForTests();
    delete (window as any).AudioContext;
    delete (window as any).speechSynthesis;
    vi.unstubAllGlobals();
  });

  async function flushMicrotasks() {
    for (let i = 0; i < 16; i++) {
      await Promise.resolve();
    }
  }

  it('loads Kokoro worker, tracks loading state, synthesizes chunks, and plays audio', async () => {
    expect(isTtsSupported()).toBe(true);
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        available: true,
        model: 'model_quantized.onnx',
        voice: 'af_heart.bin',
        tokenizer: 'tokenizer.json',
        wasm: 'ort-wasm-simd-threaded.wasm',
        sample_rate: 24000,
        version: 'abc123',
      }),
    });

    speakMessage('sharkfin:50', 'First sentence. Second sentence.');
    flush();
    expect(speakingMessageKey()).toBe('sharkfin:50');
    expect(ttsLoadingMessageKey()).toBe('sharkfin:50');

    await flushMicrotasks();
    expect(fetchMock).toHaveBeenCalledWith('/tts/manifest.json', { cache: 'no-store' });
    expect(MockWorker.instances).toHaveLength(1);
    const worker = MockWorker.instances[0];
    expect(worker.posted[0]).toMatchObject({
      type: 'init',
      manifest: expect.objectContaining({ available: true, version: 'abc123' }),
    });

    worker.emit('message', { type: 'ready' });
    await flushMicrotasks();

    const synthMsg = worker.posted.find((m) => m.type === 'synthesize');
    expect(synthMsg).toBeTruthy();
    worker.emit('message', {
      type: 'audio',
      id: synthMsg.id,
      samples: new Float32Array([0.1, 0.2]),
      sampleRate: 24000,
    });
    await flushMicrotasks();

    flush();
    expect(ttsLoadingMessageKey()).toBeNull();
    expect(speakingMessageKey()).toBe('sharkfin:50');
    expect(createdSources).toHaveLength(1);
    expect(createdSources[0].start).toHaveBeenCalledTimes(1);

    createdSources[0].onended?.();
    await flushMicrotasks();
    flush();
    expect(speakingMessageKey()).toBeNull();
  });

  it('cancels loading and stops active audio on toggleSpeakMessage', async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        available: true,
        model: 'model_quantized.onnx',
        voice: 'af_heart.bin',
        tokenizer: 'tokenizer.json',
        sample_rate: 24000,
        version: 'abc123',
      }),
    });

    toggleSpeakMessage('sharkfin:51', 'Cancel during loading');
    flush();
    expect(ttsLoadingMessageKey()).toBe('sharkfin:51');
    toggleSpeakMessage('sharkfin:51', 'Cancel during loading');
    flush();
    expect(ttsLoadingMessageKey()).toBeNull();
    expect(speakingMessageKey()).toBeNull();

    await flushMicrotasks();
    expect(MockWorker.instances).toHaveLength(0);
  });

  it('stops on a second toggle in the same task, before Solid flushes', () => {
    fetchMock.mockReturnValue(new Promise(() => {}));
    toggleSpeakMessage('sharkfin:54', 'Twice');
    toggleSpeakMessage('sharkfin:54', 'Twice');
    flush();
    expect(ttsLoadingMessageKey()).toBeNull();
    expect(speakingMessageKey()).toBeNull();
  });

  it('falls back to Web Speech when manifest reports unavailable', async () => {
    const speak = vi.fn();
    vi.stubGlobal('SpeechSynthesisUtterance', FakeUtterance);
    Object.defineProperty(window, 'speechSynthesis', {
      configurable: true,
      value: {
        speak,
        cancel: vi.fn(),
        resume: vi.fn(),
        getVoices: () => [{ default: true, lang: 'en-US' } as SpeechSynthesisVoice],
      },
    });
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({ available: false }),
    });

    speakMessage('sharkfin:52', 'Fallback hello');
    await flushMicrotasks();
    flush();
    expect(ttsLoadingMessageKey()).toBeNull();
    expect(speak).toHaveBeenCalledTimes(1);
    expect((speak.mock.calls[0][0] as FakeUtterance).text).toBe('Fallback hello');
  });

  it('surfaces ttsError when neural worker fails and Web Speech is unavailable', async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        available: true,
        model: 'model_quantized.onnx',
        voice: 'af_heart.bin',
        tokenizer: 'tokenizer.json',
        sample_rate: 24000,
        version: 'abc123',
      }),
    });

    speakMessage('sharkfin:53', 'Failure check');
    await flushMicrotasks();
    MockWorker.instances[0].emit('message', { type: 'error', message: 'WASM download failed' });
    await flushMicrotasks();

    flush();
    expect(ttsLoadingMessageKey()).toBeNull();
    expect(speakingMessageKey()).toBeNull();
    expect(ttsError()).toEqual({ key: 'sharkfin:53', message: 'WASM download failed' });
  });
});

describe('formatMessageForSpeech timestamps', () => {
  const iso = '2026-12-13T21:46Z';

  it('speaks prose timestamps as local time', () => {
    const spoken = formatTimestampForSpeech(iso);
    expect(formatMessageForSpeech(`deploy at ${iso}.`)).toBe(`deploy at ${spoken}.`);
    expect(formatMessageForSpeech(`deploy at **${iso}**`)).toBe(`deploy at ${spoken}`);
  });

  it('leaves code and URLs alone', () => {
    expect(formatMessageForSpeech(`run \`--since ${iso}\``)).toBe(`run --since ${iso}`);
    expect(formatMessageForSpeech(`\`\`\`\n${iso}\n\`\`\``)).toBe('code block');
    expect(formatMessageForSpeech(`see https://x.test/a,${iso}`)).toBe('see link');
  });
});
