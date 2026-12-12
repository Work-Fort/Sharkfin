// SPDX-License-Identifier: Apache-2.0
import { dictionary } from 'cmu-pronouncing-dictionary';

const ACRONYMS: Record<string, string> = {
  api: 'a p i',
  arm: 'arm',
  cd: 'c d',
  ci: 'c i',
  cli: 'c l i',
  cpu: 'c p u',
  db: 'd b',
  dns: 'd n s',
  gb: 'gigabytes',
  gpu: 'g p u',
  http: 'h t t p',
  https: 'h t t p s',
  ip: 'i p',
  json: 'jason',
  kb: 'kilobytes',
  mb: 'megabytes',
  mtls: 'm t l s',
  oidc: 'o i d c',
  onnx: 'onyx',
  pr: 'p r',
  ram: 'ram',
  sql: 'sequel',
  sse: 's s e',
  ssh: 's s h',
  tls: 't l s',
  tts: 't t s',
  ui: 'u i',
  url: 'u r l',
  ux: 'u x',
  vps: 'v p s',
  wasm: 'wasm',
  ws: 'w s',
};

const VOWEL_IPA: Record<string, string> = {
  AA: 'ɑ',
  AE: 'æ',
  AO: 'ɔ',
  AW: 'aʊ',
  AY: 'aɪ',
  EH: 'ɛ',
  EY: 'eɪ',
  IH: 'ɪ',
  IY: 'iː',
  OW: 'oʊ',
  OY: 'ɔɪ',
  UH: 'ʊ',
  UW: 'uː',
};

const CONSONANT_IPA: Record<string, string> = {
  B: 'b',
  CH: 'tʃ',
  D: 'd',
  DH: 'ð',
  F: 'f',
  G: 'ɡ',
  HH: 'h',
  JH: 'dʒ',
  K: 'k',
  L: 'l',
  M: 'm',
  N: 'n',
  NG: 'ŋ',
  P: 'p',
  R: 'ɹ',
  S: 's',
  SH: 'ʃ',
  T: 't',
  TH: 'θ',
  V: 'v',
  W: 'w',
  Y: 'j',
  Z: 'z',
  ZH: 'ʒ',
};

const ONES = [
  'zero', 'one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight', 'nine',
  'ten', 'eleven', 'twelve', 'thirteen', 'fourteen', 'fifteen', 'sixteen', 'seventeen', 'eighteen', 'nineteen',
];
const TENS = ['', '', 'twenty', 'thirty', 'forty', 'fifty', 'sixty', 'seventy', 'eighty', 'ninety'];

function numberToWords(n: number): string {
  if (!Number.isFinite(n) || n < 0 || !Number.isInteger(n)) {
    return String(n);
  }
  if (n < 20) return ONES[n];
  if (n < 100) {
    const tens = Math.floor(n / 10);
    const rem = n % 10;
    return rem === 0 ? TENS[tens] : `${TENS[tens]} ${ONES[rem]}`;
  }
  if (n < 1000) {
    const hundreds = Math.floor(n / 100);
    const rem = n % 100;
    return rem === 0 ? `${ONES[hundreds]} hundred` : `${ONES[hundreds]} hundred ${numberToWords(rem)}`;
  }
  if (n < 1000000) {
    const thousands = Math.floor(n / 1000);
    const rem = n % 1000;
    return rem === 0 ? `${numberToWords(thousands)} thousand` : `${numberToWords(thousands)} thousand ${numberToWords(rem)}`;
  }
  return Array.from(String(n))
    .map((d) => ONES[Number(d)] ?? d)
    .join(' ');
}

function digitsToWords(raw: string): string {
  return Array.from(raw)
    .map((d) => ONES[Number(d)] ?? d)
    .join(' ');
}

function expandNumbersAndSymbols(text: string): string {
  return text
    // Semver / dotted versions like v0.34.0 or 1.2.3
    .replace(/\bv?(\d+(?:\.\d+)+)\b/gi, (full, nums: string) => {
      const prefix = full[0] === 'v' || full[0] === 'V' ? 'version ' : '';
      return prefix + nums.split('.').map(digitsToWords).join(' point ');
    })
    // Currency like $42 or $4.50
    .replace(/\$(\d+)(?:\.(\d{1,2}))?\b/g, (_m, dollars: string, cents?: string) => {
      const dNum = Number(dollars);
      const dWords = `${numberToWords(dNum)} ${dNum === 1 ? 'dollar' : 'dollars'}`;
      if (!cents) return dWords;
      const cNum = Number(cents.padEnd(2, '0'));
      return `${dWords} and ${numberToWords(cNum)} ${cNum === 1 ? 'cent' : 'cents'}`;
    })
    // Percentages like 50% or 12.5%
    .replace(/(\d+(?:\.\d+)?)%/g, (_m, num: string) => `${num} percent`)
    // Decimals like 3.14
    .replace(/\b(\d+)\.(\d+)\b/g, (_m, whole: string, frac: string) => {
      return `${numberToWords(Number(whole))} point ${digitsToWords(frac)}`;
    })
    // Standalone integers
    .replace(/\b(\d+)\b/g, (_m, raw: string) => {
      if (raw.length > 6 || (raw.length > 1 && raw.startsWith('0'))) {
        return digitsToWords(raw);
      }
      return numberToWords(Number(raw));
    });
}

function arpabetToIpa(arpa: string): string {
  const parts = arpa.trim().split(/\s+/);
  let out = '';
  for (const rawPhone of parts) {
    if (!rawPhone) continue;
    const match = rawPhone.match(/^([A-Z]+)([012])?$/);
    if (!match) continue;
    const base = match[1];
    const stress = match[2];
    const prefix = stress === '1' ? 'ˈ' : stress === '2' ? 'ˌ' : '';
    if (base === 'AH') {
      out += prefix + (stress === '0' || !stress ? 'ə' : 'ʌ');
      continue;
    }
    if (base === 'ER') {
      out += prefix + (stress === '0' || !stress ? 'ɚ' : 'ɜɹ');
      continue;
    }
    if (VOWEL_IPA[base]) {
      out += prefix + VOWEL_IPA[base];
      continue;
    }
    if (CONSONANT_IPA[base]) {
      out += CONSONANT_IPA[base];
    }
  }
  return out;
}

const VOICED_FINALS = /[bdɡvðzmŋlɹjwɑæɔʌəɛɚɜiɪoʊu]$/;

function suffixInflection(lowerWord: string): string | null {
  if (lowerWord.endsWith("'s") && lowerWord.length > 2) {
    const stem = dictionary[lowerWord.slice(0, -2)];
    if (stem) {
      const ipa = arpabetToIpa(stem);
      if (/[szʃʒʧʤ]$/.test(ipa)) return `${ipa}ɪz`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'z' : 's');
    }
  }

  if (lowerWord.endsWith('ing') && lowerWord.length > 4) {
    const stem = lowerWord.slice(0, -3);
    const hit = dictionary[stem] ?? dictionary[`${stem}e`];
    if (hit) return `${arpabetToIpa(hit)}ɪŋ`;
  }

  if (lowerWord.endsWith('ed') && lowerWord.length > 3) {
    const stem = lowerWord.slice(0, -2);
    const hit = dictionary[stem] ?? dictionary[lowerWord.slice(0, -1)];
    if (hit) {
      const ipa = arpabetToIpa(hit);
      if (/[td]$/.test(ipa)) return `${ipa}ɪd`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'd' : 't');
    }
  }

  if (lowerWord.endsWith('ly') && lowerWord.length > 3) {
    const hit = dictionary[lowerWord.slice(0, -2)];
    if (hit) return `${arpabetToIpa(hit)}liː`;
  }

  if (lowerWord.endsWith('es') && lowerWord.length > 3) {
    const hit = dictionary[lowerWord.slice(0, -2)];
    if (hit) return `${arpabetToIpa(hit)}ɪz`;
  }

  if (lowerWord.endsWith('s') && lowerWord.length > 2) {
    const hit = dictionary[lowerWord.slice(0, -1)];
    if (hit) {
      const ipa = arpabetToIpa(hit);
      if (/[szʃʒ]$/.test(ipa)) return `${ipa}ɪz`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'z' : 's');
    }
  }

  return null;
}

const SINGLE_LETTER_FALLBACK: Record<string, string> = {
  a: 'æ',
  b: 'b',
  c: 'k',
  d: 'd',
  e: 'ɛ',
  f: 'f',
  g: 'ɡ',
  h: 'h',
  i: 'ɪ',
  j: 'dʒ',
  k: 'k',
  l: 'l',
  m: 'm',
  n: 'n',
  o: 'ɑ',
  p: 'p',
  q: 'k',
  r: 'ɹ',
  s: 's',
  t: 't',
  u: 'ʌ',
  v: 'v',
  w: 'w',
  x: 'ks',
  y: 'iː',
  z: 'z',
};

function ruleBasedG2p(word: string): string {
  const clean = word.toLowerCase().replace(/[^a-z]/g, '');
  if (!clean) return '';

  let out = '';
  let i = 0;
  while (i < clean.length) {
    const rem = clean.slice(i);
    // Ordered trigraphs & digraphs before single letters.
    if (rem.startsWith('tch')) {
      out += 'tʃ';
      i += 3;
      continue;
    }
    if (rem.startsWith('igh')) {
      out += 'aɪ';
      i += 3;
      continue;
    }
    if (rem.startsWith('tion') || rem.startsWith('sion')) {
      out += 'ʃən';
      i += 4;
      continue;
    }
    if (rem.startsWith('ch')) {
      out += 'tʃ';
      i += 2;
      continue;
    }
    if (rem.startsWith('sh')) {
      out += 'ʃ';
      i += 2;
      continue;
    }
    if (rem.startsWith('th')) {
      out += 'θ';
      i += 2;
      continue;
    }
    if (rem.startsWith('ph')) {
      out += 'f';
      i += 2;
      continue;
    }
    if (rem.startsWith('ng')) {
      out += 'ŋ';
      i += 2;
      continue;
    }
    if (rem.startsWith('qu')) {
      out += 'kw';
      i += 2;
      continue;
    }
    if (rem.startsWith('ck')) {
      out += 'k';
      i += 2;
      continue;
    }
    if (rem.startsWith('wh')) {
      out += 'w';
      i += 2;
      continue;
    }
    if (rem.startsWith('ee') || rem.startsWith('ea')) {
      out += 'iː';
      i += 2;
      continue;
    }
    if (rem.startsWith('oo')) {
      out += 'uː';
      i += 2;
      continue;
    }
    if (rem.startsWith('ai') || rem.startsWith('ay')) {
      out += 'eɪ';
      i += 2;
      continue;
    }
    if (rem.startsWith('oi') || rem.startsWith('oy')) {
      out += 'ɔɪ';
      i += 2;
      continue;
    }
    if (rem.startsWith('ou') || rem.startsWith('ow')) {
      out += 'aʊ';
      i += 2;
      continue;
    }
    if (rem.startsWith('au') || rem.startsWith('aw')) {
      out += 'ɔ';
      i += 2;
      continue;
    }
    if (rem.startsWith('ar')) {
      out += 'ɑɹ';
      i += 2;
      continue;
    }
    if (rem.startsWith('or')) {
      out += 'ɔɹ';
      i += 2;
      continue;
    }
    if (rem.startsWith('er') || rem.startsWith('ir') || rem.startsWith('ur')) {
      out += 'ɜɹ';
      i += 2;
      continue;
    }

    const ch = clean[i];
    const next = clean[i + 1] ?? '';

    // Collapse double identical consonants (e.g., "tt" -> "t").
    if (ch === next && CONSONANT_IPA[ch.toUpperCase()]) {
      out += SINGLE_LETTER_FALLBACK[ch] ?? '';
      i += 2;
      continue;
    }

    // Silent trailing 'e' on multi-syllable/CVCe words.
    if (ch === 'e' && i === clean.length - 1 && clean.length > 2 && !/[aeiou]/.test(clean[i - 1])) {
      i += 1;
      continue;
    }

    // Soft c / g before front vowels.
    if (ch === 'c' && (next === 'e' || next === 'i' || next === 'y')) {
      out += 's';
      i += 1;
      continue;
    }
    if (ch === 'g' && (next === 'e' || next === 'i' || next === 'y')) {
      out += 'dʒ';
      i += 1;
      continue;
    }

    if (ch === 'y' && i === 0) {
      out += 'j';
      i += 1;
      continue;
    }

    out += SINGLE_LETTER_FALLBACK[ch] ?? '';
    i += 1;
  }
  return out;
}

function lookupWordIpa(rawWord: string): string {
  const lower = rawWord.toLowerCase();
  const acronym = ACRONYMS[lower];
  if (acronym) {
    return acronym
      .split(/\s+/)
      .map((part) => lookupWordIpa(part))
      .join(' ');
  }

  const direct = dictionary[lower];
  if (direct) {
    return arpabetToIpa(direct);
  }

  const inflected = suffixInflection(lower);
  if (inflected) {
    return inflected;
  }

  return ruleBasedG2p(lower);
}

function lookupParts(token: string): string {
  // Split hyphenated or camelCase identifiers so compound names pronounce naturally.
  const subParts = token
    .replace(/([a-z])([A-Z])/g, '$1 $2')
    .split(/[-_]+/)
    .flatMap((part) => part.split(/\s+/))
    .filter(Boolean);

  if (subParts.length <= 1) {
    return lookupWordIpa(token);
  }
  return subParts.map((part) => lookupWordIpa(part)).filter(Boolean).join(' ');
}

/** Converts English text to Kokoro IPA phonemes using CMUdict (ISC) and rule fallbacks. */
export function textToPhonemes(text: string): string {
  const normalized = expandNumbersAndSymbols(text)
    .replace(/\.\.\./g, '…')
    .replace(/--/g, '—');

  const tokens = normalized.match(/[a-zA-Z]+(?:['’][a-zA-Z]+)?(?:[-_][a-zA-Z]+)*|[.,!?;:—…]/g);
  if (!tokens || tokens.length === 0) return '';

  const out: string[] = [];
  for (const tok of tokens) {
    if (/^[.,!?;:—…]$/.test(tok)) {
      if (out.length > 0) {
        out[out.length - 1] += tok;
      } else {
        out.push(tok);
      }
      continue;
    }
    const cleanTok = tok.replace(/’/g, "'");
    const ipa = lookupParts(cleanTok);
    if (ipa) out.push(ipa);
  }

  return out.join(' ').trim();
}

/**
 * Encodes Kokoro IPA strings into vocab ID arrays capped at maxTokens (default 510
 * so [0, ...ids, 0] fits within Kokoro's 512 context window).
 */
export function tokenizePhonemes(
  phonemes: string,
  vocab: Record<string, number>,
  maxTokens = 510,
): number[][] {
  const clean = phonemes.trim();
  if (!clean) return [];

  const words = clean.split(/\s+/).filter(Boolean);
  const wordIds: number[][] = [];
  for (const word of words) {
    const ids: number[] = [];
    for (const ch of Array.from(word)) {
      const id = vocab[ch];
      if (id !== undefined) ids.push(id);
    }
    if (ids.length > 0) wordIds.push(ids);
  }

  if (wordIds.length === 0) return [];

  const spaceId = vocab[' '];
  const chunks: number[][] = [];
  let current: number[] = [];

  for (const ids of wordIds) {
    if (ids.length > maxTokens) {
      if (current.length > 0) {
        chunks.push(current);
        current = [];
      }
      for (let i = 0; i < ids.length; i += maxTokens) {
        chunks.push(ids.slice(i, i + maxTokens));
      }
      continue;
    }

    const needed = current.length === 0 ? ids.length : ids.length + (spaceId !== undefined ? 1 : 0);
    if (current.length + needed > maxTokens) {
      chunks.push(current);
      current = [...ids];
    } else {
      if (current.length > 0 && spaceId !== undefined) {
        current.push(spaceId);
      }
      current.push(...ids);
    }
  }

  if (current.length > 0) chunks.push(current);
  return chunks;
}
