// SPDX-License-Identifier: Apache-2.0
import * as ort from 'onnxruntime-web/wasm';
import { textToPhonemes, tokenizePhonemes, type MisakiLexicon } from './g2p';

interface TTSManifest {
  available: boolean;
  model: string;
  voice: string;
  tokenizer: string;
  lexicon?: string;
  wasm?: string;
  wasm_js?: string;
  sample_rate: number;
  version: string;
}

type WorkerRequest =
  | { type: 'init'; baseUrl: string; manifest: TTSManifest }
  | { type: 'synthesize'; id: number; text: string };

interface TokenizerJSON {
  model?: {
    vocab?: Record<string, number>;
  };
}

const CACHE_NAME = 'sharkfin-tts-v1';
const VOICE_DIM = 256;

const workerScope = self as unknown as {
  postMessage(message: unknown, transfer?: Transferable[]): void;
  addEventListener(type: 'message', listener: (ev: MessageEvent<WorkerRequest>) => void): void;
};

let session: ort.InferenceSession | null = null;
let voiceFloats: Float32Array | null = null;
let vocab: Record<string, number> | null = null;
let lexicon: MisakiLexicon = {};
let sampleRate = 24000;

async function fetchCachedBytes(url: string): Promise<ArrayBuffer> {
  if (typeof caches !== 'undefined') {
    try {
      const cache = await caches.open(CACHE_NAME);
      const cached = await cache.match(url);
      if (cached && cached.ok) {
        return await cached.arrayBuffer();
      }
      const res = await fetch(url);
      if (!res.ok) {
        throw new Error(`HTTP ${res.status} fetching ${url}`);
      }
      await cache.put(url, res.clone());
      return await res.arrayBuffer();
    } catch (err) {
      if (err instanceof Error && err.message.startsWith('HTTP ')) {
        throw err;
      }
      // Fall through to plain fetch if CacheStorage quota/origin check fails.
    }
  }

  const res = await fetch(url);
  if (!res.ok) {
    throw new Error(`HTTP ${res.status} fetching ${url}`);
  }
  return await res.arrayBuffer();
}

function trimSilence(
  samples: Float32Array,
  rate: number,
  keepLeadMs = 20,
  keepTailMs = 60,
  threshold = 0.004,
): Float32Array {
  let first = -1;
  let last = -1;
  for (let i = 0; i < samples.length; i++) {
    if (Math.abs(samples[i]) > threshold) {
      first = i;
      break;
    }
  }
  if (first === -1) return new Float32Array(0);

  for (let i = samples.length - 1; i >= first; i--) {
    if (Math.abs(samples[i]) > threshold) {
      last = i;
      break;
    }
  }

  const lead = Math.floor((keepLeadMs / 1000) * rate);
  const tail = Math.floor((keepTailMs / 1000) * rate);
  const start = Math.max(0, first - lead);
  const end = Math.min(samples.length, last + 1 + tail);
  return samples.slice(start, end);
}

function appendFloat32Arrays(arrays: Float32Array[]): Float32Array {
  if (arrays.length === 0) return new Float32Array(0);
  if (arrays.length === 1) return arrays[0];
  let total = 0;
  for (const a of arrays) total += a.length;
  const out = new Float32Array(total);
  let offset = 0;
  for (const a of arrays) {
    out.set(a, offset);
    offset += a.length;
  }
  return out;
}

async function handleInit(baseUrl: string, manifest: TTSManifest): Promise<void> {
  if (session && voiceFloats && vocab) {
    workerScope.postMessage({ type: 'ready' });
    return;
  }

  // Only enable multi-threaded WASM when SharedArrayBuffer / crossOriginIsolated is available.
  const canThread = Boolean((globalThis as { crossOriginIsolated?: boolean }).crossOriginIsolated);
  const cores = typeof navigator !== 'undefined' && navigator.hardwareConcurrency ? navigator.hardwareConcurrency : 2;
  ort.env.wasm.numThreads = canThread ? Math.min(4, cores) : 1;
  ort.env.wasm.proxy = false;

  const cleanBase = baseUrl.replace(/\/$/, '');
  const versionSuffix = manifest.version ? `?v=${encodeURIComponent(manifest.version)}` : '';
  const modelUrl = `${cleanBase}/${manifest.model}${versionSuffix}`;
  const voiceUrl = `${cleanBase}/${manifest.voice}${versionSuffix}`;
  const tokenizerUrl = `${cleanBase}/${manifest.tokenizer}${versionSuffix}`;
  const lexiconUrl = manifest.lexicon ? `${cleanBase}/${manifest.lexicon}${versionSuffix}` : '';

  if (manifest.wasm && manifest.wasm_js) {
    ort.env.wasm.wasmPaths = {
      wasm: `${cleanBase}/${manifest.wasm}${versionSuffix}`,
      mjs: `${cleanBase}/${manifest.wasm_js}${versionSuffix}`,
    };
  } else if (manifest.wasm) {
    ort.env.wasm.wasmPaths = `${cleanBase}/`;
  }

  const [modelBuf, voiceBuf, tokenizerBuf, lexiconBuf] = await Promise.all([
    fetchCachedBytes(modelUrl),
    fetchCachedBytes(voiceUrl),
    fetchCachedBytes(tokenizerUrl),
    lexiconUrl ? fetchCachedBytes(lexiconUrl) : Promise.resolve(null),
  ]);

  const decoder = new TextDecoder();
  const tokenizerJson = JSON.parse(decoder.decode(tokenizerBuf)) as TokenizerJSON;
  const parsedVocab = tokenizerJson.model?.vocab;
  if (!parsedVocab) {
    throw new Error('Invalid Kokoro tokenizer.json (missing model.vocab)');
  }
  const parsedLexicon = lexiconBuf
    ? (JSON.parse(decoder.decode(lexiconBuf)) as MisakiLexicon)
    : {};

  const loadedSession = await ort.InferenceSession.create(new Uint8Array(modelBuf), {
    executionProviders: ['wasm'],
  });

  session = loadedSession;
  voiceFloats = new Float32Array(voiceBuf);
  vocab = parsedVocab;
  lexicon = parsedLexicon;
  sampleRate = manifest.sample_rate || 24000;
  workerScope.postMessage({ type: 'ready' });
}

async function handleSynthesize(id: number, text: string): Promise<void> {
  if (!session || !voiceFloats || !vocab) {
    throw new Error('TTS model is not initialized');
  }

  const phonemes = textToPhonemes(text, lexicon);
  const slices = tokenizePhonemes(phonemes, vocab, 510);
  if (slices.length === 0) {
    const empty = new Float32Array(0);
    workerScope.postMessage({ type: 'audio', id, samples: empty, sampleRate }, [empty.buffer]);
    return;
  }

  const maxRow = Math.max(0, Math.floor(voiceFloats.length / VOICE_DIM) - 1);
  const audioParts: Float32Array[] = [];

  for (let i = 0; i < slices.length; i++) {
    const tokens = slices[i];
    const padded = new BigInt64Array(tokens.length + 2);
    padded[0] = 0n;
    for (let j = 0; j < tokens.length; j++) {
      padded[j + 1] = BigInt(tokens[j]);
    }
    padded[tokens.length + 1] = 0n;

    const styleRow = Math.min(tokens.length, maxRow);
    const styleSlice = voiceFloats.slice(styleRow * VOICE_DIM, (styleRow + 1) * VOICE_DIM);

    const inputIdsTensor = new ort.Tensor('int64', padded, [1, padded.length]);
    const styleTensor = new ort.Tensor('float32', styleSlice, [1, VOICE_DIM]);
    const speedTensor = new ort.Tensor('float32', new Float32Array([1.0]), [1]);

    const outputs = await session.run({
      input_ids: inputIdsTensor,
      style: styleTensor,
      speed: speedTensor,
    });
    const outName = session.outputNames[0] ?? Object.keys(outputs)[0];
    const outTensor = outputs[outName];
    const raw = outTensor?.data as Float32Array | undefined;
    if (raw && raw.length > 0) {
      const leadMs = i === 0 ? 20 : 10;
      const tailMs = i === slices.length - 1 ? 60 : 25;
      const trimmed = trimSilence(raw, sampleRate, leadMs, tailMs);
      if (trimmed.length > 0) {
        audioParts.push(trimmed);
      }
    }
  }

  const samples = appendFloat32Arrays(audioParts);
  workerScope.postMessage({ type: 'audio', id, samples, sampleRate }, [samples.buffer]);
}

workerScope.addEventListener('message', async (ev: MessageEvent<WorkerRequest>) => {
  const msg = ev.data;
  if (!msg) return;
  try {
    if (msg.type === 'init') {
      await handleInit(msg.baseUrl, msg.manifest);
    } else if (msg.type === 'synthesize') {
      await handleSynthesize(msg.id, msg.text);
    }
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    const id = msg.type === 'synthesize' ? msg.id : undefined;
    workerScope.postMessage({ type: 'error', id, message });
  }
});
