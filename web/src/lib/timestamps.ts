// SPDX-License-Identifier: Apache-2.0

export type TimestampSegment =
  | { type: 'text'; value: string }
  | { type: 'timestamp'; value: string };

// Only full date-times with an explicit zone: anything less is ambiguous.
const TIMESTAMP_RE =
  /(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?(Z|([+-])(\d{2}):?(\d{2}))/g;
const BEFORE_RE = /[\s([{"'<>,;|—–]/;
const AFTER_RE = /^(?:$|[\s)\]}"'<>,;:!?|—–]|\.(?![a-zA-Z0-9]))/;
const MARKDOWN_MARKER_RE = /[*_~]/;

function toDate(m: RegExpMatchArray): Date | null {
  const [, y, mo, d, h, mi, s = '00', fraction = '', zone, sign, zh, zm] = m;
  const month = Number(mo);
  const day = Number(d);
  // Date rolls impossible days over (Feb 31 -> Mar 3), so check the calendar ourselves.
  const lastDay = new Date(Date.UTC(2000, month, 0));
  lastDay.setUTCFullYear(Number(y), month, 0);
  if (month < 1 || month > 12 || day < 1 || day > lastDay.getUTCDate()) return null;
  if (Number(h) > 23 || Number(mi) > 59 || Number(s) > 59) return null;
  if (zone !== 'Z' && (Number(zh) > 23 || Number(zm) > 59)) return null;
  const offset = zone === 'Z' ? 'Z' : `${sign}${zh}:${zm}`;
  const ms = fraction.padEnd(3, '0').slice(0, 3);
  const date = new Date(`${y}-${mo}-${d}T${h}:${mi}:${s}.${ms}${offset}`);
  return Number.isNaN(date.getTime()) ? null : date;
}

/** Parses a whole string as a timestamp with an explicit zone; null if it is anything else. */
export function parseTimestamp(value: string): Date | null {
  const match = value.matchAll(TIMESTAMP_RE).next().value;
  return match && match[0] === value ? toDate(match) : null;
}

/**
 * Splits prose into text and timestamp segments. Matches inside URLs, paths and
 * identifiers are left as text. `markdown` also accepts emphasis markers as
 * boundaries, for callers working on unrendered message bodies.
 */
export function splitTimestamps(text: string, opts: { markdown?: boolean } = {}): TimestampSegment[] {
  const segments: TimestampSegment[] = [];
  const isMarker = (c: string) => Boolean(opts.markdown) && MARKDOWN_MARKER_RE.test(c);
  let last = 0;
  for (const match of text.matchAll(TIMESTAMP_RE)) {
    const start = match.index;
    const end = start + match[0].length;
    const before = text[start - 1] ?? '';
    const after = text.slice(end);
    if (before && !BEFORE_RE.test(before) && !isMarker(before)) continue;
    if (!AFTER_RE.test(after) && !isMarker(after[0])) continue;
    // A comma or bracket can be part of a URL, so look at the whole word.
    if (/:\/\/\S*$/.test(text.slice(last, start))) continue;
    if (!toDate(match)) continue;
    if (start > last) segments.push({ type: 'text', value: text.slice(last, start) });
    segments.push({ type: 'timestamp', value: match[0] });
    last = end;
  }
  if (last < text.length) segments.push({ type: 'text', value: text.slice(last) });
  return segments;
}
