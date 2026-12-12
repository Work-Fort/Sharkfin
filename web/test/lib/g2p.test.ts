// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { textToPhonemes, tokenizePhonemes } from '../../src/lib/g2p';

const SAMPLE_VOCAB: Record<string, number> = {
  ' ': 16,
  '.': 4,
  ',': 3,
  '!': 5,
  '?': 6,
  'ˈ': 156,
  'ˌ': 157,
  'ː': 158,
  a: 43,
  b: 44,
  d: 46,
  e: 47,
  f: 48,
  h: 50,
  i: 51,
  j: 52,
  k: 53,
  l: 54,
  m: 55,
  n: 56,
  o: 57,
  p: 58,
  s: 61,
  t: 62,
  u: 63,
  v: 64,
  w: 65,
  z: 68,
  ɑ: 69,
  æ: 72,
  ɔ: 76,
  ð: 81,
  ə: 83,
  ɚ: 85,
  ɛ: 86,
  ɜ: 87,
  ɡ: 92,
  ɪ: 102,
  ŋ: 112,
  θ: 119,
  ɹ: 123,
  ʃ: 131,
  ʊ: 135,
  ʌ: 138,
  ʒ: 147,
  'ʤ': 82,
  'ʧ': 133,
};

describe('g2p', () => {
  it('converts common English words with CMUdict stress and Kokoro IPA characters', () => {
    const ipa = textToPhonemes('Hello, world!');
    expect(ipa).toMatch(/həlˈoʊ, wˈɜɹld!|hɛlˈoʊ, wˈɜɹld!/);
    expect(ipa).not.toContain('r'); // Uses U+0279 ɹ, not ASCII r
  });

  it('expands versions, numbers, percentages, currency, and acronyms', () => {
    const version = textToPhonemes('v0.35.0');
    expect(version).toContain('vˈɜɹʒən');
    expect(version).toContain('pˈɔɪnt');
    expect(version).toContain('zˈɪɹoʊ');

    const percent = textToPhonemes('$42 is 50%');
    expect(percent).toContain('dˈɑlɚz');
    expect(percent).toContain('pɚsˈɛnt');

    const api = textToPhonemes('API TTS');
    expect(api.split(/\s+/).length).toBeGreaterThanOrEqual(6);
  });

  it('falls back gracefully for OOV words and hyphenated identifiers', () => {
    const oov = textToPhonemes('sharkfin-debug');
    expect(oov.length).toBeGreaterThan(0);
    expect(oov).toContain('ʃ');
    expect(oov).toContain('ɡ'); // uses IPA script ɡ when applicable or clean consonants
  });

  it('splits tokenized phoneme chunks cleanly at maxTokens boundaries', () => {
    const repeated = Array.from({ length: 40 }, () => textToPhonemes('hello')).join(' ');
    const chunks = tokenizePhonemes(repeated, SAMPLE_VOCAB, 25);
    expect(chunks.length).toBeGreaterThan(1);
    for (const chunk of chunks) {
      expect(chunk.length).toBeGreaterThan(0);
      expect(chunk.length).toBeLessThanOrEqual(25);
    }
  });

  it('returns empty slices for blank input', () => {
    expect(textToPhonemes('   ')).toBe('');
    expect(tokenizePhonemes('', SAMPLE_VOCAB)).toEqual([]);
  });
});
