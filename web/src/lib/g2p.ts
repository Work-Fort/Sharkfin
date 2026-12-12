// SPDX-License-Identifier: Apache-2.0

export type LexiconEntry = string | { DEFAULT?: string | null; [pos: string]: string | null | undefined };
export type MisakiLexicon = Record<string, LexiconEntry>;

// Exact-case tech acronyms mapped directly to joined Kokoro v1.0 phonemes (no spaces).
const EXACT_ACRONYMS: Record<string, string> = {
  API: 'ˌApˌiˈI',
  ARM: 'ˈɑɹm',
  AWS: 'ˌAdˌʌbᵊljˌuˈɛs',
  CD: 'sˌidˈi',
  CDN: 'sˌidˌiˈɛn',
  CI: 'sˌiˈI',
  CLI: 'sˌiɛlˈI',
  CPU: 'sˌipˌijˈu',
  CSS: 'sˌiɛsˈɛs',
  DB: 'dˌibˈi',
  DM: 'dˌiˈɛm',
  DNS: 'dˌiɛnˈɛs',
  ELF: 'ˈɛlf',
  GB: 'ɡˈɪɡəbIts',
  GPU: 'ʤˌipˌijˈu',
  HTTP: 'ˌAʧtˌitˌipˈi',
  HTTPS: 'ˌAʧtˌitˌipˌiˈɛs',
  IP: 'ˌIpˈi',
  JSON: 'ʤˈAsən',
  KB: 'kˈɪləbIts',
  MB: 'mˈɛɡəbIts',
  MCP: 'ˌɛmsˌipˈi',
  OIDC: 'ˌOˌIdˌisˈi',
  ONNX: 'ˈɑnɪks',
  OS: 'ˌOˈɛs',
  PR: 'pˌiˈɑɹ',
  RAM: 'ɹˈæm',
  RBAC: 'ˈɑɹbæk',
  REST: 'ɹˈɛst',
  RPC: 'ˌɑɹpˌisˈi',
  SDK: 'ˌɛsdˌikˈA',
  SQL: 'sˈikwəl',
  SSE: 'ˌɛsɛsˈi',
  SSH: 'ˌɛsɛsˈAʧ',
  TLS: 'tˌiɛlˈɛs',
  TS: 'tˌiˈɛs',
  TTS: 'tˌitˌiˈɛs',
  UI: 'jˌuˈI',
  URL: 'jˌuɑɹˈɛl',
  UUID: 'jˌujˌuˌIdˈi',
  UX: 'jˌuˈɛks',
  VPS: 'vˌipˌiˈɛs',
  WASM: 'wˈæzəm',
  WS: 'dˌʌbᵊljˌuˈɛs',
  mTLS: 'ˌɛmtˌiɛlˈɛs',
};

// Lowercase tech tokens always pronounced as acronyms even when normalized to lowercase.
const LOWER_ACRONYMS: Record<string, string> = {
  http: 'ˌAʧtˌitˌipˈi',
  https: 'ˌAʧtˌitˌipˌiˈɛs',
  json: 'ʤˈAsən',
  mtls: 'ˌɛmtˌiɛlˈɛs',
  oidc: 'ˌOˌIdˌisˈi',
  onnx: 'ˈɑnɪks',
  wasm: 'wˈæzəm',
};

const BUILTIN_COMMON_WORDS: Record<string, string> = {
  zero: 'zˈɪɹO',
  one: 'wˈʌn',
  two: 'tˈu',
  three: 'θɹˈi',
  four: 'fˈɔɹ',
  five: 'fˈIv',
  six: 'sˈɪks',
  seven: 'sˈɛvən',
  eight: 'ˈAt',
  nine: 'nˈIn',
  ten: 'tˈɛn',
  eleven: 'ɪlˈɛvən',
  twelve: 'twˈɛlv',
  thirteen: 'θˈɜɹtˈin',
  fourteen: 'fˈɔɹtˈin',
  fifteen: 'fˈɪftˈin',
  sixteen: 'sˈɪkstˈin',
  seventeen: 'sˈɛvəntˈin',
  eighteen: 'ˈAtˈin',
  nineteen: 'nˈIntˈin',
  twenty: 'twˈɛnti',
  thirty: 'θˈɜɹɾi',
  forty: 'fˈɔɹɾi',
  fifty: 'fˈɪfti',
  sixty: 'sˈɪksti',
  seventy: 'sˈɛvənti',
  eighty: 'ˈAɾi',
  ninety: 'nˈInɾi',
  hundred: 'hˈʌndɹəd',
  thousand: 'θˈWzənd',
  version: 'vˈɜɹʒən',
  point: 'pˈYnt',
  percent: 'pɚsˈɛnt',
  dollar: 'dˈɑlɚ',
  dollars: 'dˈɑlɚz',
  cent: 'sˈɛnt',
  cents: 'sˈɛnts',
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
    .replace(/\bv?(\d+(?:\.\d+)+)\b/gi, (full, nums: string) => {
      const prefix = full[0] === 'v' || full[0] === 'V' ? 'version ' : '';
      return prefix + nums.split('.').map(digitsToWords).join(' point ');
    })
    .replace(/\$(\d+)(?:\.(\d{1,2}))?\b/g, (_m, dollars: string, cents?: string) => {
      const dNum = Number(dollars);
      const dWords = `${numberToWords(dNum)} ${dNum === 1 ? 'dollar' : 'dollars'}`;
      if (!cents) return dWords;
      const cNum = Number(cents.padEnd(2, '0'));
      return `${dWords} and ${numberToWords(cNum)} ${cNum === 1 ? 'cent' : 'cents'}`;
    })
    .replace(/(\d+(?:\.\d+)?)%/g, (_m, num: string) => `${num} percent`)
    .replace(/\b(\d+)\.(\d+)\b/g, (_m, whole: string, frac: string) => {
      return `${numberToWords(Number(whole))} point ${digitsToWords(frac)}`;
    })
    .replace(/\b(\d+)\b/g, (_m, raw: string) => {
      if (raw.length > 6 || (raw.length > 1 && raw.startsWith('0'))) {
        return digitsToWords(raw);
      }
      return numberToWords(Number(raw));
    });
}

function unwrapLexicon(entry: LexiconEntry | undefined): string | null {
  if (typeof entry === 'string') return entry;
  if (entry && typeof entry.DEFAULT === 'string') return entry.DEFAULT;
  return null;
}

function lookupDirectLexicon(word: string, lexicon?: MisakiLexicon): string | null {
  if (lexicon) {
    const exact = unwrapLexicon(lexicon[word]);
    if (exact) return exact;
    const lowerHit = unwrapLexicon(lexicon[word.toLowerCase()]);
    if (lowerHit) return lowerHit;
  }
  return BUILTIN_COMMON_WORDS[word.toLowerCase()] ?? null;
}

const VOICED_FINALS = /[bdɡvðzmŋlɹɾjwAIOQWYaeiouæɑɔəɚɛɜɪʊʌɐᵻ]$/;

function suffixInflection(lowerWord: string, lexicon?: MisakiLexicon): string | null {
  if (lowerWord.endsWith("'s") && lowerWord.length > 2) {
    const ipa = lookupDirectLexicon(lowerWord.slice(0, -2), lexicon);
    if (ipa) {
      if (/[szʃʒʧʤ]$/.test(ipa)) return `${ipa}ɪz`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'z' : 's');
    }
  }

  if (lowerWord.endsWith('ing') && lowerWord.length > 4) {
    const stem = lowerWord.slice(0, -3);
    const ipa = lookupDirectLexicon(stem, lexicon) ?? lookupDirectLexicon(`${stem}e`, lexicon);
    if (ipa) return `${ipa}ɪŋ`;
  }

  if (lowerWord.endsWith('ed') && lowerWord.length > 3) {
    const stem = lowerWord.slice(0, -2);
    const ipa = lookupDirectLexicon(stem, lexicon) ?? lookupDirectLexicon(lowerWord.slice(0, -1), lexicon);
    if (ipa) {
      if (/[tdɾ]$/.test(ipa)) return `${ipa}ɪd`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'd' : 't');
    }
  }

  if (lowerWord.endsWith('ly') && lowerWord.length > 3) {
    const ipa = lookupDirectLexicon(lowerWord.slice(0, -2), lexicon);
    if (ipa) return `${ipa}li`;
  }

  if (lowerWord.endsWith('er') && lowerWord.length > 3) {
    const ipa = lookupDirectLexicon(lowerWord.slice(0, -2), lexicon) ?? lookupDirectLexicon(lowerWord.slice(0, -1), lexicon);
    if (ipa) return `${ipa}ɚ`;
  }

  if (lowerWord.endsWith('est') && lowerWord.length > 4) {
    const ipa = lookupDirectLexicon(lowerWord.slice(0, -3), lexicon) ?? lookupDirectLexicon(lowerWord.slice(0, -2), lexicon);
    if (ipa) return `${ipa}ɪst`;
  }

  if (lowerWord.endsWith('es') && lowerWord.length > 3) {
    const ipa = lookupDirectLexicon(lowerWord.slice(0, -2), lexicon);
    if (ipa) {
      if (/[szʃʒʧʤ]$/.test(ipa)) return `${ipa}ɪz`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'z' : 's');
    }
  }

  if (lowerWord.endsWith('s') && lowerWord.length > 2) {
    const ipa = lookupDirectLexicon(lowerWord.slice(0, -1), lexicon);
    if (ipa) {
      if (/[szʃʒʧʤ]$/.test(ipa)) return `${ipa}ɪz`;
      return ipa + (VOICED_FINALS.test(ipa) ? 'z' : 's');
    }
  }

  return null;
}

// Emits Kokoro v1.0 misaki-native IPA symbols (no 'ː').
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
  j: 'ʤ',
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
  y: 'i',
  z: 'z',
};

const DOUBLE_CONSONANTS = new Set(['b', 'd', 'f', 'g', 'k', 'l', 'm', 'n', 'p', 'r', 's', 't', 'z']);
const KOKORO_VOWELS = /^[AIOQWYaeiouæɑɔəɚɛɜɪʊʌɐᵻ]/;

function addPrimaryStressOnFirstVowel(ipa: string): string {
  if (!ipa || ipa.includes('ˈ') || ipa.includes('ˌ')) return ipa;
  const chars = Array.from(ipa);
  for (let i = 0; i < chars.length; i++) {
    if (KOKORO_VOWELS.test(chars[i])) {
      return `${chars.slice(0, i).join('')}ˈ${chars.slice(i).join('')}`;
    }
  }
  return ipa;
}

function ruleBasedG2p(word: string): string {
  const clean = word.toLowerCase().replace(/[^a-z]/g, '');
  if (!clean) return '';

  let out = '';
  let i = 0;
  while (i < clean.length) {
    const rem = clean.slice(i);
    if (rem.startsWith('tch')) {
      out += 'ʧ';
      i += 3;
      continue;
    }
    if (rem.startsWith('igh')) {
      out += 'I';
      i += 3;
      continue;
    }
    if (rem.startsWith('tion') || rem.startsWith('sion')) {
      out += 'ʃən';
      i += 4;
      continue;
    }
    if (rem.startsWith('ch')) {
      out += 'ʧ';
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
      out += 'i';
      i += 2;
      continue;
    }
    if (rem.startsWith('oo')) {
      out += 'u';
      i += 2;
      continue;
    }
    if (rem.startsWith('ai') || rem.startsWith('ay')) {
      out += 'A';
      i += 2;
      continue;
    }
    if (rem.startsWith('oi') || rem.startsWith('oy')) {
      out += 'Y';
      i += 2;
      continue;
    }
    if (rem.startsWith('ou') || rem.startsWith('ow')) {
      out += 'W';
      i += 2;
      continue;
    }
    if (rem.startsWith('oa')) {
      out += 'O';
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

    if (ch === next && DOUBLE_CONSONANTS.has(ch)) {
      out += SINGLE_LETTER_FALLBACK[ch] ?? '';
      i += 2;
      continue;
    }

    if (ch === 'e' && i === clean.length - 1 && clean.length > 2 && !/[aeiou]/.test(clean[i - 1])) {
      i += 1;
      continue;
    }

    if (ch === 'c' && (next === 'e' || next === 'i' || next === 'y')) {
      out += 's';
      i += 1;
      continue;
    }
    if (ch === 'g' && (next === 'e' || next === 'i' || next === 'y')) {
      out += 'ʤ';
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

  return clean.length > 1 ? addPrimaryStressOnFirstVowel(out) : out;
}

function lookupWordIpa(rawWord: string, lexicon?: MisakiLexicon): string {
  if (rawWord === 'a') return 'ɐ';
  if (EXACT_ACRONYMS[rawWord]) return EXACT_ACRONYMS[rawWord];

  const lower = rawWord.toLowerCase();
  if (LOWER_ACRONYMS[lower]) return LOWER_ACRONYMS[lower];

  const direct = lookupDirectLexicon(rawWord, lexicon);
  if (direct) return direct;

  const inflected = suffixInflection(lower, lexicon);
  if (inflected) return inflected;

  return ruleBasedG2p(lower);
}

function lookupTokenParts(token: string, lexicon?: MisakiLexicon): string {
  if (token === 'a') return 'ɐ';
  // Try whole token first if exact-case lexicon matches (e.g., contractions/hyphenated entries).
  const whole = EXACT_ACRONYMS[token] ?? lookupDirectLexicon(token, lexicon);
  if (whole) return whole;

  const subParts = token
    .replace(/([a-z])([A-Z])/g, '$1 $2')
    .split(/[-_]+/)
    .flatMap((part) => part.split(/\s+/))
    .filter(Boolean);

  if (subParts.length <= 1) {
    return lookupWordIpa(token, lexicon);
  }
  return subParts.map((part) => lookupWordIpa(part, lexicon)).filter(Boolean).join(' ');
}

/** Converts English text to Kokoro v1.0 (misaki) IPA phonemes. */
export function textToPhonemes(text: string, lexicon?: MisakiLexicon): string {
  const normalized = expandNumbersAndSymbols(text)
    .replace(/\.\.\./g, '…')
    .replace(/--/g, '—');

  const tokens = normalized.match(/[a-zA-Z]+(?:['’][a-zA-Z]+)?(?:[-_][a-zA-Z]+)*|[.,!?;:—…]/g);
  if (!tokens || tokens.length === 0) return '';

  interface Item {
    kind: 'punct' | 'word';
    raw: string;
    ipa: string;
  }

  const items: Item[] = [];
  for (const tok of tokens) {
    if (/^[.,!?;:—…]$/.test(tok)) {
      items.push({ kind: 'punct', raw: tok, ipa: tok });
      continue;
    }
    const cleanTok = tok.replace(/’/g, "'");
    const ipa = lookupTokenParts(cleanTok, lexicon);
    if (ipa) {
      items.push({ kind: 'word', raw: cleanTok, ipa });
    }
  }

  // Contextual "the": ði before vowel-initial phonemes, ðə before consonant-initial words.
  for (let i = 0; i < items.length; i++) {
    if (items[i].kind === 'word' && items[i].raw.toLowerCase() === 'the') {
      const nextWord = items.slice(i + 1).find((it) => it.kind === 'word');
      const nextStartsVowel = nextWord
        ? KOKORO_VOWELS.test(nextWord.ipa.replace(/^[ˈˌ]+/, ''))
        : false;
      items[i].ipa = nextStartsVowel ? 'ði' : 'ðə';
    }
  }

  const out: string[] = [];
  for (const it of items) {
    if (it.kind === 'punct') {
      if (out.length > 0) {
        out[out.length - 1] += it.ipa;
      } else {
        out.push(it.ipa);
      }
    } else {
      out.push(it.ipa);
    }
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
