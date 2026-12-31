// SPDX-License-Identifier: Apache-2.0
// Slash commands typed in the composer, and Scope's window.__WORKFORT_COMMANDS__ bridge that lists,
// completes and runs them (#workfort#1416). Absent in standalone mode: `/` is then plain text.
import type {
  CommandCardMetadata,
  MessageMetadata,
  SlashCommandGroup,
  SlashCommandMeter,
  SlashCommandSummary,
} from '@workfort/sharkfin-client';
import { currentFort, entityTone, isSafeEntityRoute } from './entities';

export type { SlashCommandGroup, SlashCommandMeter, SlashCommandSummary };

/** The fort commands run in: the active one. */
export const currentFortForCommands = currentFort;

export interface SlashCommandDescriptor {
  name: string;
  description: string;
  usage?: string;
  service?: string;
  serviceLabel?: string;
  /** The app's icon: an http(s) URL or a path on this origin. */
  serviceIcon?: string;
  aliases?: readonly string[];
  argPlaceholder?: string;
  hasCompletions?: boolean;
  shareable?: boolean;
}

export interface SlashCommandCompletion {
  id: string;
  label: string;
  subtitle?: string;
  badge?: string;
  tone?: string;
}

export interface SlashCommandContext {
  fort?: string;
  channel?: string;
  signal?: AbortSignal;
}

export type PaceStatus = 'idle' | 'under' | 'on' | 'over' | 'critical';

export interface QuotasWindow {
  window: string;
  label?: string;
  shortLabel?: string;
  primary?: boolean;
  percent: number;
  remaining?: number;
  lengthSeconds?: number | null;
  active?: boolean;
  startedAt?: number | null;
  resetsAt?: number | string | null;
  at?: number | string;
  pacePercent?: number | null;
  paceDelta?: number | null;
  paceStatus?: PaceStatus | null;
}

export interface QuotasPool {
  id: string;
  provider: string;
  account: string;
  headroom?: number;
  tightest?: string;
  updatedAt?: number | string;
  fresh?: boolean;
  stale?: boolean;
  ageSeconds?: number;
  windows?: readonly QuotasWindow[];
}

/** Allot GET /v1/pools. */
export interface QuotasPoolsResponse {
  at?: number | string;
  freshForSeconds?: number;
  recommended?: string;
  pools?: readonly QuotasPool[];
}

export interface QuotasResult {
  ok: true;
  kind: 'quotas';
  title: string;
  route?: string;
  fetchedAt: string;
  data: QuotasPoolsResponse;
  markdown?: string;
  shareable?: boolean;
}

export interface MarkdownResult {
  ok: true;
  kind: 'markdown';
  title?: string;
  body: string;
  /** The body as meters. Untrusted: read it with parseSummary. */
  summary?: SlashCommandSummary;
  route?: string;
  markdown?: string;
  shareable?: boolean;
}

export interface NavigateResult {
  ok: true;
  kind: 'navigate';
  route: string;
  shareable?: boolean;
}

export interface CommandError {
  ok: false;
  code: 'unavailable' | 'forbidden' | 'invalid' | 'not_found' | 'failed' | (string & {});
  message: string;
}

export interface ArmoryCommandPreview {
  name: string;
  description: string;
  usage?: string;
}

/** An app in the Armory, Scope's store of apps to equip a fort with. */
export interface ArmoryApp {
  id: string;
  name: string;
  label?: string;
  version: string;
  tagline: string;
  category: string;
  author: string;
  license: string;
  iconUrl?: string;
  status: 'installed' | 'available';
  compatible: boolean;
  incompatibleReason?: string;
  /** Where an installed app opens; absent for headless services. */
  openRoute?: string;
  installRoute: string;
  commands?: readonly ArmoryCommandPreview[];
}

/** /armory: the Armory's apps. Only ever visible to you (never shared). */
export interface ArmoryResult {
  ok: true;
  kind: 'armory';
  title?: string;
  query: string;
  categories: readonly string[];
  storeRoute: string;
  apps: readonly ArmoryApp[];
  markdown?: string;
  shareable?: false;
}

export type SlashCommandResult = QuotasResult | MarkdownResult | ArmoryResult | NavigateResult | CommandError;
/** A result that may be shared to the channel as a card. */
export type CardResult = QuotasResult | MarkdownResult;

export interface WorkFortCommandBridge {
  list(opts?: { fort?: string }): Promise<readonly SlashCommandDescriptor[]>;
  /** Called when list() would change (fort switch, service connect, Armory equip). Returns unsubscribe. */
  subscribe(cb: () => void): () => void;
  complete?(name: string, query: string, ctx?: SlashCommandContext): Promise<readonly SlashCommandCompletion[]>;
  execute(name: string, args: string, ctx?: SlashCommandContext): Promise<SlashCommandResult>;
}

declare global {
  interface Window {
    /** Set by Scope when Sharkfin is mounted in it. Absent in standalone mode. */
    __WORKFORT_COMMANDS__?: WorkFortCommandBridge;
  }
}

/** Scope's command bridge, or undefined in standalone mode. */
export function getCommandBridge(): WorkFortCommandBridge | undefined {
  if (typeof window === 'undefined') return undefined;
  const bridge = window.__WORKFORT_COMMANDS__;
  return bridge && typeof bridge.list === 'function' && typeof bridge.execute === 'function' ? bridge : undefined;
}

const NAME_CHARS = /^[A-Za-z0-9_:.-]*$/;
const NAME_RE = /^[A-Za-z0-9_][A-Za-z0-9_:.-]*$/;

export type CommandTrigger =
  /** Typing the command name: `/query`. `end` is where the name ends. */
  | { mode: 'command'; query: string; end: number }
  /** Typing arguments: `/name query`. `start`..`end` is the argument text. */
  | { mode: 'args'; name: string; query: string; start: number; end: number };

/** A slash command being typed: `/` at the very start of the first line. */
export function detectCommandTrigger(text: string, caret: number): CommandTrigger | null {
  if (!text.startsWith('/')) return null;
  // Multi-line text is a message, not a command.
  if (text.includes('\n')) return null;
  const firstLine = text;
  const space = firstLine.search(/\s/);
  const nameEnd = space === -1 ? firstLine.length : space;
  const name = firstLine.slice(1, nameEnd);
  if (!NAME_CHARS.test(name) || name.startsWith(':')) return null;
  if (name.length > 0 && !NAME_RE.test(name)) return null;
  if (caret <= nameEnd) {
    return { mode: 'command', query: firstLine.slice(1, Math.max(1, caret)), end: nameEnd };
  }
  if (!name) return null;
  let start = nameEnd;
  while (start < firstLine.length && /\s/.test(firstLine[start])) start++;
  const end = firstLine.length;
  return { mode: 'args', name, query: firstLine.slice(start, end), start, end };
}

export interface CommandMatch {
  command: SlashCommandDescriptor;
  /** The alias the query matched, when it matched an alias and not the name. */
  alias?: string;
}

/** Commands matching a query by name, alias, service or service label (name prefix first). */
export function filterCommands(list: readonly SlashCommandDescriptor[], query: string): CommandMatch[] {
  const q = query.trim().toLowerCase();
  const ranked: { match: CommandMatch; rank: number; i: number }[] = [];
  list.forEach((command, i) => {
    if (!command || typeof command.name !== 'string') return;
    if (!q) {
      ranked.push({ match: { command }, rank: 0, i });
      return;
    }
    const name = command.name.toLowerCase();
    const alias = (command.aliases ?? []).find((a) => a.toLowerCase().startsWith(q))
      ?? (command.aliases ?? []).find((a) => a.toLowerCase().includes(q));
    let rank = -1;
    if (name.startsWith(q)) rank = 0;
    else if (alias && alias.toLowerCase().startsWith(q)) rank = 1;
    else if (name.includes(q)) rank = 2;
    else if (alias) rank = 3;
    else if (command.service?.toLowerCase().includes(q) || command.serviceLabel?.toLowerCase().includes(q)) rank = 4;
    if (rank < 0) return;
    ranked.push({ match: rank === 1 || rank === 3 ? { command, alias } : { command }, rank, i });
  });
  ranked.sort((a, b) => a.rank - b.rank || a.i - b.i);
  return ranked.map((r) => r.match);
}

/**
 * A command's argument hint in plain words: `<id or title>` is `id or title`. From the usage, without
 * the command's own name, when there is no placeholder. '' when it takes no argument.
 */
export function argHint(command: Pick<SlashCommandDescriptor, 'argPlaceholder' | 'usage'>): string {
  const hint = command.argPlaceholder?.trim() || (command.usage ?? '').trim().replace(/^\/\S+\s*/, '');
  return hint.replace(/[[\]<>]/g, '').replace(/\s+/g, ' ').trim();
}

/** The command a typed name means, by name or alias (case-insensitive). */
export function resolveCommand(
  list: readonly SlashCommandDescriptor[],
  name: string,
): SlashCommandDescriptor | undefined {
  const n = name.toLowerCase();
  return (
    list.find((c) => c.name.toLowerCase() === n) ??
    list.find((c) => (c.aliases ?? []).some((a) => a.toLowerCase() === n))
  );
}

export interface ParsedSlash {
  name: string;
  args: string;
  /** `--share` was given (it is removed from args). */
  share: boolean;
}

/** Splits `/name args` into its parts and takes out a `--share` flag. Null for anything else. */
export function parseSlashInput(text: string): ParsedSlash | null {
  const trimmed = text.trim();
  if (!trimmed.startsWith('/') || trimmed.includes('\n')) return null;
  const m = trimmed.match(/^\/(\S+)(?:\s+([\s\S]*))?$/);
  if (!m || !NAME_RE.test(m[1])) return null;
  const tokens = (m[2] ?? '').split(/\s+/).filter(Boolean);
  const share = tokens.includes('--share');
  return { name: m[1], args: tokens.filter((t) => t !== '--share').join(' '), share };
}

export type VoidColor = 'default' | 'error' | 'warning' | 'success' | 'info';

const PACE_COLORS: Record<PaceStatus, VoidColor> = {
  idle: 'default',
  under: 'success',
  on: 'success',
  over: 'warning',
  critical: 'error',
};

/** The progress bar colour for a window's pace status. */
export function paceColor(status: PaceStatus | null | undefined): VoidColor {
  return (status && PACE_COLORS[status]) || 'default';
}

const TONE_COLORS: Record<string, VoidColor> = {
  neutral: 'default',
  danger: 'error',
  info: 'info',
  success: 'success',
  warning: 'warning',
};

/** A meter's or a row's state: a word, and the colour of its dot (`error` shows a warning triangle). */
export interface CardState {
  text: string;
  color: VoidColor;
}

const PACE_WORDS: Partial<Record<PaceStatus, string>> = {
  under: 'Under pace',
  on: 'On pace',
  over: 'Over pace',
  critical: 'Over pace',
};

/** Where a /quotas window stands against its pace; undefined when idle or unknown. */
export function windowState(w: QuotasWindow): CardState | undefined {
  if (w.percent >= 100) return { text: 'Limit reached', color: 'error' };
  const text = w.paceStatus && PACE_WORDS[w.paceStatus];
  return text ? { text, color: paceColor(w.paceStatus) } : undefined;
}

/**
 * A meter's state: the one the service names, else the one its `detail` speaks of, else the detail
 * itself unless it only repeats the usage.
 */
export function meterState(m: SlashCommandMeter): CardState | undefined {
  const color = completionColor(m.tone);
  if (m.state) return { text: m.state, color };
  const detail = m.detail;
  if (!detail) return undefined;
  if (/\blimit reached\b/i.test(detail)) return { text: 'Limit reached', color };
  const pace = /\b(under|on|over) pace\b/i.exec(detail)?.[1].toLowerCase() as PaceStatus | undefined;
  if (pace) return { text: PACE_WORDS[pace]!, color };
  if (m.percent !== undefined && /^\d+(\.\d+)?% used$/i.test(detail)) return undefined;
  return { text: detail, color };
}

/** What the pointer shows over a meter's bar: the service's hint, else a detail the state shortened. */
export function meterHint(m: SlashCommandMeter): string | undefined {
  return m.targetHint || (m.detail && m.detail !== meterState(m)?.text ? m.detail : undefined);
}

const STATE_WORDS: Record<string, VoidColor> = {
  online: 'success', running: 'success', ready: 'success', healthy: 'success', active: 'success', ok: 'success',
  done: 'success', completed: 'success', connected: 'success',
  busy: 'warning', waiting: 'warning', pending: 'warning', degraded: 'warning', blocked: 'warning', away: 'warning',
  failed: 'error', error: 'error', unhealthy: 'error', down: 'error',
  offline: 'default', idle: 'default', stopped: 'default',
};

/** The colour of a text that is a state (`Online`, `3 of 3 online`); undefined for any other text. */
export function stateColor(text: string): VoidColor | undefined {
  const t = text.trim().toLowerCase();
  const count = /^(\d+)(?: of |\s*\/\s*)(\d+) (?:online|ready|running|healthy)$/.exec(t);
  if (count) return Number(count[1]) >= Number(count[2]) ? 'success' : 'warning';
  return Object.hasOwn(STATE_WORDS, t) ? STATE_WORDS[t] : undefined;
}

const COMMAND_TITLES: Record<string, string> = { roster: 'Agents', workitem: 'Work item', workitems: 'Work items' };

/** A command's name as a title, without its namespace: `hive:team_docs` is `Team docs`. */
export function commandTitle(command: string): string {
  const name = command.slice(command.lastIndexOf(':') + 1);
  if (Object.hasOwn(COMMAND_TITLES, name)) return COMMAND_TITLES[name];
  const words = name.replace(/[-_.]+/g, ' ').trim() || command;
  return words[0].toUpperCase() + words.slice(1);
}

const PROVIDER_NAMES: Record<string, string> = {
  anthropic: 'Anthropic', antigravity: 'Antigravity', google: 'Google', openai: 'OpenAI', openrouter: 'OpenRouter',
};

/** A provider ID as its name; one we don't know stays as given. */
export function providerName(provider: string): string {
  return Object.hasOwn(PROVIDER_NAMES, provider) ? PROVIDER_NAMES[provider] : provider;
}

/** The colour for the tone of a completion or a meter. */
export function completionColor(tone: string | undefined): VoidColor {
  return (tone && TONE_COLORS[tone]) || 'default';
}

/** The pace mark on the bar: only for an active window with a known pace. */
export function paceTarget(w: QuotasWindow): number | undefined {
  return w.active !== false && typeof w.pacePercent === 'number' && Number.isFinite(w.pacePercent)
    ? w.pacePercent
    : undefined;
}

/** `+8% vs pace`, or '' when there is no delta. */
export function formatPaceDelta(delta: number | null | undefined): string {
  if (typeof delta !== 'number' || !Number.isFinite(delta)) return '';
  const r = Math.round(delta);
  return `${r > 0 ? '+' : r < 0 ? '-' : '±'}${Math.abs(r)}% vs pace`;
}

/**
 * A timestamp (epoch ms or ISO string) as ISO 8601 UTC, or '' when it isn't one.
 * Epochs of 0 or less (Allot's idle windows send `resetsAt: 0`) and non-finite
 * numbers mean "no time", not 1970.
 */
export function toIsoUtc(value: number | string | null | undefined): string {
  if (value == null || value === '') return '';
  if (typeof value === 'number' && (!Number.isFinite(value) || value <= 0)) return '';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return '';
  return d.toISOString().replace(/\.000Z$/, 'Z');
}

/** A window's readable name. Allot's short labels ("3p-wk") are cryptic, so they are only a fallback. */
export function windowLabel(w: QuotasWindow): string {
  return w.label || w.shortLabel || w.window;
}

/**
 * Time left in words, in the largest unit and the next one down: `6 days 23 hours`, `2 days`, `4 minutes`;
 * `max: 1` gives the largest alone. Units that are zero are left out. '' when no time is left.
 */
export function formatTimeLeft(ms: number, max = 2): string {
  if (!(ms > 0) || !Number.isFinite(ms)) return '';
  const minutes = Math.floor(ms / 60_000);
  if (minutes === 0) return 'less than a minute';
  const parts: [number, string][] = [
    [Math.floor(minutes / 1440), 'day'],
    [Math.floor(minutes / 60) % 24, 'hour'],
    [minutes % 60, 'minute'],
  ];
  const first = parts.findIndex(([n]) => n > 0);
  return parts
    .slice(first, first + max)
    .filter(([n]) => n > 0)
    .map(([n, unit]) => `${n} ${unit}${n === 1 ? '' : 's'}`)
    .join(' ');
}

const isObject = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

class InvalidSummary extends Error {}

/** One line of plain text; '' when left out. */
function summaryText(value: unknown): string {
  if (value === undefined || value === null) return '';
  if (typeof value !== 'string') throw new InvalidSummary('text is not a string');
  for (let i = 0; i < value.length; i++) {
    const c = value.charCodeAt(i);
    if (c < 0x20 || c === 0x7f) throw new InvalidSummary('text has control characters');
  }
  return value.trim();
}

function summaryPercent(value: unknown): number | undefined {
  if (value === undefined || value === null) return undefined;
  if (typeof value !== 'number' || !(value >= 0 && value <= 100)) throw new InvalidSummary('percentage is not from 0 to 100');
  return value;
}

const RFC3339 = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$/;

function summaryTime(value: unknown): string | undefined {
  if (value === undefined || value === null) return undefined;
  const iso = typeof value === 'string' && RFC3339.test(value) ? toIsoUtc(value) : '';
  if (!iso) throw new InvalidSummary('not a time');
  return iso;
}

/** A path on this origin, without anything that could lead out of the service's UI it points into. */
function summaryRoute(value: unknown): string | undefined {
  if (value === undefined || value === null || value === '') return undefined;
  if (!isSafeEntityRoute(value) || !value.startsWith('/') || value.includes('//') || /[{}]|%(2e|2f|5c)/i.test(value)) {
    throw new InvalidSummary('unsafe route');
  }
  if (value.split(/[?#]/, 1)[0].split('/').some((s) => s === '.' || s === '..')) throw new InvalidSummary('unsafe route');
  return value;
}

function summaryList(value: unknown): Record<string, unknown>[] {
  if (value === undefined || value === null) return [];
  if (!Array.isArray(value) || !value.every(isObject)) throw new InvalidSummary('not a list of objects');
  return value;
}

function summaryMeter(raw: Record<string, unknown>): SlashCommandMeter {
  const meter: SlashCommandMeter = { label: summaryText(raw.label), tone: entityTone(summaryText(raw.tone)) };
  const percent = summaryPercent(raw.percent);
  if (percent !== undefined) meter.percent = percent;
  const target = summaryPercent(raw.targetPercent);
  if (target !== undefined) meter.targetPercent = target;
  const detail = summaryText(raw.detail);
  if (detail) meter.detail = detail;
  const state = summaryText(raw.state);
  if (state) meter.state = state;
  const targetHint = summaryText(raw.targetHint);
  if (targetHint) meter.targetHint = targetHint;
  const resetsAt = summaryTime(raw.resetsAt);
  if (resetsAt) meter.resetsAt = resetsAt;
  return meter;
}

function summaryGroup(raw: Record<string, unknown>): SlashCommandGroup {
  const stale = raw.stale ?? false;
  if (typeof stale !== 'boolean') throw new InvalidSummary('stale is not a boolean');
  const group: SlashCommandGroup = { title: summaryText(raw.title), stale, meters: summaryList(raw.meters).map(summaryMeter) };
  const subtitle = summaryText(raw.subtitle);
  if (subtitle) group.subtitle = subtitle;
  return group;
}

/**
 * Reads the meters of a Markdown result, from the bridge or a shared snapshot. Undefined when there
 * are none or any part is invalid: the Markdown body then stands alone.
 */
export function parseSummary(raw: unknown): SlashCommandSummary | undefined {
  if (!isObject(raw)) return undefined;
  try {
    const groups = summaryList(raw.groups).map(summaryGroup);
    if (!groups.length) return undefined;
    const summary: SlashCommandSummary = { groups };
    const observedAt = summaryTime(raw.observedAt);
    if (observedAt) summary.observedAt = observedAt;
    const route = summaryRoute(raw.route);
    if (route) summary.route = route;
    return summary;
  } catch (err) {
    if (err instanceof InvalidSummary) return undefined;
    throw err;
  }
}

/** Whether a result may be posted to the channel. */
export function isShareable(result: SlashCommandResult): result is CardResult {
  if (!result.ok) return false;
  if (result.kind !== 'quotas' && result.kind !== 'markdown') return false;
  return result.shareable !== false;
}

/** Whether an icon URL is safe to load: http(s), or a rooted path on this origin. */
export function isSafeIconUrl(url: unknown): url is string {
  if (typeof url !== 'string' || !url) return false;
  for (let i = 0; i < url.length; i++) {
    const c = url.charCodeAt(i);
    if (c <= 0x20 || c === 0x7f) return false;
  }
  if (url.startsWith('/')) return !url.startsWith('//') && !url.includes('\\');
  try {
    const { protocol } = new URL(url);
    return protocol === 'http:' || protocol === 'https:';
  } catch {
    return false;
  }
}

/** Whether an icon URL is on this origin: anyone can post a shared card, so its icon must not call another site. */
export function isOwnOriginIconUrl(url: unknown): url is string {
  return isSafeIconUrl(url) && new URL(url, window.location.href).origin === window.location.origin;
}

export function armoryAppName(app: ArmoryApp): string {
  return app.label || app.name;
}

/** Apps matching a search (name, label, tagline, category, author, commands) and a category. */
export function filterArmoryApps(apps: readonly ArmoryApp[], query: string, category?: string): ArmoryApp[] {
  const q = query.trim().toLowerCase();
  const has = (v: unknown) => typeof v === 'string' && v.toLowerCase().includes(q);
  return apps.filter((app) => {
    if (!app || typeof app !== 'object') return false;
    if (category && app.category !== category) return false;
    if (!q) return true;
    return (
      has(app.name) || has(app.label) || has(app.tagline) || has(app.category) || has(app.author) ||
      (Array.isArray(app.commands) && app.commands.some((c) => has(c?.name) || has(c?.description)))
    );
  });
}

/** `1.2.3` as `v1.2.3`; anything already starting with v, or not starting with a digit, as given. */
export function formatVersion(version: string | undefined): string {
  if (!version) return '';
  return /^\d/.test(version) ? `v${version}` : version;
}

/** A one- or two-letter monogram for an app without an icon. */
export function appInitials(name: string): string {
  const words = name.split(/[\s_.:-]+/).filter(Boolean);
  if (!words.length) return '?';
  return words.slice(0, 2).map((w) => w[0].toUpperCase()).join('');
}

/** Plain-text summary of a /quotas result for CLI/MCP readers. */
export function quotasSummary(result: QuotasResult, now: number = Date.now()): string {
  const lines = [`**${result.title}**`];
  const pools = result.data?.pools ?? [];
  if (!pools.length) lines.push('', 'No pools.');
  for (const pool of pools) {
    lines.push('', `${pool.provider} / ${pool.account}${pool.stale ? ' (stale)' : ''}`);
    for (const w of pool.windows ?? []) {
      const pace: string[] = [];
      const target = paceTarget(w);
      if (target !== undefined) pace.push(`pace ${Math.round(target)}%`);
      const delta = formatPaceDelta(w.paceDelta);
      if (delta) pace.push(delta);
      if (w.paceStatus) pace.push(w.paceStatus);
      const resetsAt = toIsoUtc(w.resetsAt);
      const left = resetsAt && formatTimeLeft(Date.parse(resetsAt) - now);
      const resets = !resetsAt ? '' : left ? `, resets ${resetsAt} (in ${left})` : `, reset ${resetsAt}`;
      lines.push(`- ${windowLabel(w)}: ${Math.round(w.percent)}%${pace.length ? ` (${pace.join(', ')})` : ''}${resets}`);
    }
  }
  const at = toIsoUtc(result.fetchedAt);
  if (at) lines.push('', `Fetched ${at}`);
  return lines.join('\n');
}

/** The message body for a shared result: the bridge's markdown, else a summary. */
export function shareBody(result: CardResult): string {
  if (result.markdown) return result.markdown;
  if (result.kind === 'markdown') return result.title ? `**${result.title}**\n\n${result.body}` : result.body;
  return quotasSummary(result);
}

export interface CommandCardEnvelope extends MessageMetadata {
  command_card: CommandCardMetadata;
}

/** Message metadata carrying a shared command result. */
export function buildCommandCardMetadata(
  command: string,
  result: CardResult,
  body: string,
  app?: Pick<SlashCommandDescriptor, 'serviceIcon' | 'serviceLabel'>,
): CommandCardEnvelope {
  const summary = result.kind === 'markdown' ? parseSummary(result.summary) : undefined;
  const card: CommandCardMetadata = {
    version: 1,
    command,
    kind: result.kind,
    fetched_at: result.kind === 'quotas' ? result.fetchedAt : summary?.observedAt ?? new Date().toISOString(),
    data: result.kind === 'quotas' ? result.data : undefined,
    // A markdown card renders the result itself; the message body (title included) is for CLI/MCP readers.
    body: result.kind === 'markdown' ? result.body : body,
  };
  if (result.title) card.title = result.title;
  if (result.route) card.route = result.route;
  if (summary) card.summary = summary;
  if (app?.serviceIcon && isSafeIconUrl(app.serviceIcon)) card.serviceIcon = app.serviceIcon;
  if (app?.serviceLabel) card.serviceLabel = app.serviceLabel;
  if (card.data === undefined) delete card.data;
  return { command_card: card };
}

/** A well-formed command card in message metadata, or null (render the body instead). */
export function parseCommandCard(metadata: MessageMetadata | undefined | null): CommandCardMetadata | null {
  const card = metadata?.command_card as unknown;
  if (!card || typeof card !== 'object' || Array.isArray(card)) return null;
  const c = card as CommandCardMetadata;
  if (typeof c.command !== 'string' || typeof c.kind !== 'string') return null;
  if (c.body !== undefined && typeof c.body !== 'string') return null;
  if (c.serviceLabel !== undefined && typeof c.serviceLabel !== 'string') return null;
  if (c.kind === 'quotas') {
    const data = c.data as QuotasPoolsResponse | undefined;
    if (!data || typeof data !== 'object' || Array.isArray(data)) return null;
    if (data.pools !== undefined && !Array.isArray(data.pools)) return null;
    return c;
  }
  if (c.kind === 'markdown') return typeof c.body === 'string' ? c : null;
  return null;
}

/** Rebuilds a card result from a shared snapshot. */
export function resultFromCard(card: CommandCardMetadata): CardResult {
  if (card.kind === 'quotas') {
    return {
      ok: true,
      kind: 'quotas',
      title: card.title ?? `/${card.command}`,
      route: card.route,
      fetchedAt: card.fetched_at ?? '',
      data: card.data as QuotasPoolsResponse,
    };
  }
  const result: MarkdownResult = { ok: true, kind: 'markdown', title: card.title, body: card.body ?? '', route: card.route };
  if (card.summary) result.summary = card.summary;
  return result;
}
