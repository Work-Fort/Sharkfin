// SPDX-License-Identifier: Apache-2.0
// WorkFort entity references (work items, Hive docs, ...) written in messages, and Scope's
// window.__WORKFORT_ENTITIES__ bridge that resolves them to titles and routes.

export type EntityTone = 'neutral' | 'info' | 'success' | 'warning' | 'danger';

export interface ResolvedEntity {
  id: string;
  /** For example 'work_item', 'memory_doc', 'role_doc'. */
  kind: string;
  title: string;
  /** Full Scope path, e.g. /forts/<fort>/flow/work-items/<id>?project_id=... */
  route: string;
  /** Flow step name, or Hive scope ('org' | 'team' | 'project' | 'agent' | 'role'). */
  status?: string;
  /** Instance name, team, project, agent or role. */
  subtitle?: string;
  tone?: EntityTone | string;
}

export interface WorkFortEntityBridge {
  /**
   * Optional prefix allowlist advertised by Scope (defaults to ['wi_', 'doc_']). Any well-formed
   * prefix works (see VALID_PREFIX); ones without a known ID pattern take 8 to 16 hex digits.
   */
  prefixes?: readonly string[];
  /** Batch-resolve IDs in the given/active fort. Missing/unauthorized IDs are omitted. */
  resolve(
    ids: string[],
    opts?: { fort?: string; signal?: AbortSignal },
  ): Promise<Record<string, ResolvedEntity>>;
  /** SPA navigation within Scope for unmodified primary clicks. */
  navigate(route: string): void;
}

declare global {
  interface Window {
    /** Set by Scope when Sharkfin is mounted in it. Absent in standalone mode. */
    __WORKFORT_ENTITIES__?: WorkFortEntityBridge;
  }
}

export const DEFAULT_ENTITY_PREFIXES: readonly string[] = ['wi_', 'doc_'];

/** Scope's entity bridge, or undefined in standalone mode. */
export function getEntityBridge(): WorkFortEntityBridge | undefined {
  if (typeof window === 'undefined') return undefined;
  const bridge = window.__WORKFORT_ENTITIES__;
  return bridge && typeof bridge.resolve === 'function' ? bridge : undefined;
}

/** The active fort's slug ('' outside /forts/<fort>/...). */
export function currentFort(): string {
  if (typeof location === 'undefined') return '';
  return location.pathname.match(/^\/forts\/([^/]+)/)?.[1] ?? '';
}

/** The ID pattern of a prefix that PREFIX_BODIES doesn't list. */
const DEFAULT_BODY = '[0-9a-f]{8,16}';

const PREFIX_BODIES: Record<string, string> = {
  wi_: '[0-9a-f]{8,12}',
  doc_: '[0-9a-f]{16}',
  ins_: '[0-9a-f]{8,12}',
  prj_: DEFAULT_BODY,
  ms_: DEFAULT_BODY,
  tm_: DEFAULT_BODY,
  stp_: '[a-z0-9_]+',
  trn_: '[a-z0-9_]+',
};

/** A well-formed prefix. It has no regex metacharacters, so it goes into a pattern unescaped. */
const VALID_PREFIX = /^[a-z][a-z0-9_]{0,15}_$/;

/** Before an ID: start of text or a delimiter (never `/`, `.`, `-`, `_`, `@`, `#` or a letter/digit). */
const BEFORE = `(^|[\\s(\\[{"',:;])`;
/** After an ID: end of text or a non-identifier character; a `.` only when no letter/digit follows. */
const AFTER = `(?=$|[^a-zA-Z0-9_/.\\-]|\\.(?![a-zA-Z0-9]))`;

const patternCache = new Map<string, { scan: RegExp; exact: RegExp } | null>();

function patternsFor(prefixes: readonly string[]): { scan: RegExp; exact: RegExp } | null {
  const key = prefixes.join('\u0000');
  let cached = patternCache.get(key);
  if (cached !== undefined) return cached;
  const alts = prefixes
    .filter((p) => typeof p === 'string' && VALID_PREFIX.test(p))
    .map((p) => `${p}${PREFIX_BODIES[p] ?? DEFAULT_BODY}`);
  cached = alts.length
    ? {
        scan: new RegExp(`${BEFORE}(${alts.join('|')})${AFTER}`, 'g'),
        exact: new RegExp(`^(?:${alts.join('|')})$`),
      }
    : null;
  patternCache.set(key, cached);
  return cached;
}

/** The prefixes to look for: the bridge's allowlist, or wi_ and doc_. */
export function activePrefixes(bridge: WorkFortEntityBridge | undefined = getEntityBridge()): readonly string[] {
  return bridge?.prefixes ?? DEFAULT_ENTITY_PREFIXES;
}

export type EntitySegment = { type: 'text'; value: string } | { type: 'entity'; id: string };

/** Splits prose into text runs and whole-token entity IDs. */
export function splitEntities(text: string, prefixes: readonly string[] = DEFAULT_ENTITY_PREFIXES): EntitySegment[] {
  const patterns = patternsFor(prefixes);
  if (!patterns || !text) return text ? [{ type: 'text', value: text }] : [];
  const out: EntitySegment[] = [];
  const re = patterns.scan;
  re.lastIndex = 0;
  let last = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    const start = m.index + m[1].length;
    if (start > last) out.push({ type: 'text', value: text.slice(last, start) });
    out.push({ type: 'entity', id: m[2] });
    last = start + m[2].length;
    if (m[0].length === 0) re.lastIndex++;
  }
  if (last < text.length) out.push({ type: 'text', value: text.slice(last) });
  return out;
}

/** The entity ID an inline code span holds, if it is exactly one (surrounding spaces aside). */
export function matchEntityCode(code: string, prefixes: readonly string[] = DEFAULT_ENTITY_PREFIXES): string | null {
  const id = code.trim();
  return patternsFor(prefixes)?.exact.test(id) ? id : null;
}

/** An entity route is safe to link: a same-origin path or an http(s) URL. */
export function isSafeEntityRoute(route: unknown): route is string {
  if (typeof route !== 'string' || !route) return false;
  for (let i = 0; i < route.length; i++) {
    const c = route.charCodeAt(i);
    if (c <= 0x20 || c === 0x7f) return false;
  }
  if (route.startsWith('/')) return !route.startsWith('//') && !route.includes('\\');
  try {
    const { protocol } = new URL(route);
    return protocol === 'http:' || protocol === 'https:';
  } catch {
    return false;
  }
}

const TONES = new Set(['neutral', 'info', 'success', 'warning', 'danger']);

/** The pill's tone, 'neutral' unless the bridge gave a known one. */
export function entityTone(tone: unknown): EntityTone {
  return typeof tone === 'string' && TONES.has(tone) ? (tone as EntityTone) : 'neutral';
}
