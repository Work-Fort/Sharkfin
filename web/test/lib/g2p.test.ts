// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { textToPhonemes, tokenizePhonemes, type MisakiLexicon } from '../../src/lib/g2p';

const SAMPLE_LEXICON: MisakiLexicon = {
  hello: 'həlˈO',
  world: 'wˈɜɹld',
  message: 'mˈɛsɪʤ',
  orange: 'ˈɔɹɪnʤ',
  server: 'sˈɜɹvɚ',
  water: 'wˈɔɾəɹ',
  that: { DEFAULT: 'ðæt', DT: 'ðˈæt' },
  deploy: 'dɪplˈY',
  the: 'ði',
  a: 'A',
};

const SAMPLE_VOCAB: Record<string, number> = {
  ' ': 16,
  '.': 4,
  ',': 3,
  '!': 5,
  '?': 6,
  A: 24,
  I: 25,
  O: 31,
  W: 39,
  Y: 41,
  'ˈ': 156,
  'ˌ': 157,
  b: 44,
  d: 46,
  f: 48,
  h: 50,
  i: 51,
  j: 52,
  k: 53,
  l: 54,
  m: 55,
  n: 56,
  p: 58,
  s: 61,
  t: 62,
  u: 63,
  v: 64,
  w: 65,
  z: 68,
  ɑ: 69,
  ɐ: 70,
  æ: 72,
  ɔ: 76,
  ð: 81,
  ʤ: 82,
  ə: 83,
  ɚ: 85,
  ɛ: 86,
  ɜ: 87,
  ɡ: 92,
  ɪ: 102,
  ŋ: 112,
  θ: 119,
  ɹ: 123,
  ɾ: 125,
  ʃ: 131,
  ʧ: 133,
  ʊ: 135,
  ʌ: 138,
  ʒ: 147,
};

describe('g2p (misaki Kokoro v1.0 native)', () => {
  it('resolves misaki string and DEFAULT dict entries with Kokoro IPA symbols', () => {
    const ipa = textToPhonemes('Hello, that world!', SAMPLE_LEXICON);
    expect(ipa).toBe('həlˈO, ðæt wˈɜɹld!');
    expect(ipa).not.toContain('ː');
    expect(ipa).not.toContain('r');
  });

  it('uses natural unstressed English articles (a -> ɐ, the -> ði / ðə)', () => {
    expect(textToPhonemes('the server', SAMPLE_LEXICON)).toBe('ðə sˈɜɹvɚ');
    expect(textToPhonemes('the orange', SAMPLE_LEXICON)).toBe('ði ˈɔɹɪnʤ');
    expect(textToPhonemes('a message', SAMPLE_LEXICON)).toBe('ɐ mˈɛsɪʤ');
  });

  it('inflects lexicon stems cleanly with Kokoro IPA endings', () => {
    expect(textToPhonemes('deployed deploying deploys', SAMPLE_LEXICON)).toBe(
      'dɪplˈYd dɪplˈYɪŋ dɪplˈYz',
    );
    expect(textToPhonemes('messages', SAMPLE_LEXICON)).toBe('mˈɛsɪʤɪz');
  });

  it('emits joined Kokoro phonemes for acronyms, versions, and numbers without spaces inside acronyms', () => {
    const version = textToPhonemes('v0.36.2', SAMPLE_LEXICON);
    expect(version).toBe('vˈɜɹʒən zˈɪɹO pˈYnt θɹˈi sˈɪks pˈYnt tˈu');

    const api = textToPhonemes('API TTS', SAMPLE_LEXICON);
    expect(api).toBe('ˌApˌiˈI tˌitˌiˈɛs');
    expect(api.split(' ')).toHaveLength(2);
  });

  it('uses Kokoro-native rule fallback without length extenders for OOV tokens', () => {
    const oov = textToPhonemes('sharkfin-debug', SAMPLE_LEXICON);
    expect(oov).toContain('ʃ');
    expect(oov).not.toContain('ː');
    const church = textToPhonemes('chatchoice', SAMPLE_LEXICON);
    expect(church).toContain('ʧ');
    expect(church).toContain('Y');
  });

  it('splits tokenized phoneme chunks cleanly at maxTokens boundaries', () => {
    const repeated = Array.from({ length: 40 }, () => textToPhonemes('hello', SAMPLE_LEXICON)).join(' ');
    const chunks = tokenizePhonemes(repeated, SAMPLE_VOCAB, 25);
    expect(chunks.length).toBeGreaterThan(1);
    for (const chunk of chunks) {
      expect(chunk.length).toBeGreaterThan(0);
      expect(chunk.length).toBeLessThanOrEqual(25);
    }
  });
});
