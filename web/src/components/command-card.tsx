// SPDX-License-Identifier: Apache-2.0
// The answer to a slash command, framed like a message from its app: only visible to you (with Refresh,
// Share to channel and Close), or a snapshot shared to the channel (message metadata `command_card`). /armory ("Equip your Fort")
// is always only visible to you.
import { createEffect, createMemo, createSignal, For, Match, onCleanup, Show, Switch } from 'solid-js';
import { formatFullTimestamp, formatLocalizedTimestamp } from '../lib/date';
import type { JSX } from '@solidjs/web';
import { getEntityBridge, isSafeEntityRoute } from '../lib/entities';
import {
  appInitials,
  commandTitle,
  armoryAppName,
  completionColor,
  filterArmoryApps,
  formatPaceDelta,
  formatTimeLeft,
  formatVersion,
  isOwnOriginIconUrl,
  isSafeIconUrl,
  isShareable,
  meterHint,
  meterState,
  paceColor,
  paceTarget,
  parseSummary,
  providerName,
  stateColor,
  toIsoUtc,
  windowLabel,
  windowState,
  type ArmoryApp,
  type ArmoryResult,
  type CardState,
  type QuotasPool,
  type QuotasResult,
  type QuotasWindow,
  type SlashCommandGroup,
  type SlashCommandMeter,
  type SlashCommandResult,
  type SlashCommandSummary,
  type VoidColor,
} from '../lib/commands';
import type { DeepLinkTarget } from '../lib/deeplink';
import { voidEvents } from '../lib/void-events';
import { flattenInlines, type BlockNode, type InlineNode } from '../lib/markdown';
import { InlineNodes, MarkdownContent, type RenderBlock, type RenderCode, type RenderText } from './markdown-content';

export interface CommandCardProps {
  /** Command name without the slash. */
  command: string;
  args?: string;
  result?: SlashCommandResult;
  loading?: boolean;
  /** When the answer came (ms), for a result that doesn't say when its values were read. */
  at?: number;
  /** The app that answered, as the command bridge names it. */
  serviceIcon?: string;
  serviceLabel?: string;
  /** A shared snapshot: no controls but its link, labelled with when it was fetched. */
  snapshot?: boolean;
  snapshotAt?: string;
  /** Who shared the snapshot. */
  sharedBy?: JSX.Element;
  /** Sits at the end of the header, such as the channel in a feed. */
  headerEnd?: JSX.Element;
  sharing?: boolean;
  shareError?: string;
  /** Runs the command again; /armory passes the search typed in the card as the new args. */
  onRefresh?: (args?: string) => void;
  onDismiss?: () => void;
  onShare?: () => void;
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}

/** A timestamp (epoch ms or ISO) in the reader's zone and hour cycle. */
function localTime(value: number | string | null | undefined): { short: string; full: string } | null {
  const iso = toIsoUtc(value);
  if (!iso) return null;
  return { short: formatLocalizedTimestamp(iso), full: formatFullTimestamp(iso) };
}

/** `Resets in 3 hours`, or `Reset 9:12 AM` once it has passed. The exact time is in the tooltip. */
function resetText(resetsAt: number | string, short: string, now: number): string {
  const left = formatTimeLeft(new Date(resetsAt).getTime() - now, 1);
  return left ? `Resets in ${left}` : `Reset ${short}`;
}

/** The time now, every 30 seconds: keeps the time left to each reset right while a card stays on screen. */
function createNow(): () => number {
  const [now, setNow] = createSignal(Date.now());
  const clock = setInterval(() => setNow(Date.now()), 30_000);
  onCleanup(() => clearInterval(clock));
  return now;
}

function WarningIcon() {
  return (
    <svg class="sf-cmd-state__warning" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M12 3.5 22 20.5H2Z M12 10v5 M12 17.6v.4" />
    </svg>
  );
}

function LockIcon() {
  return (
    <svg class="sf-command-card__lock" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M5 11h14v10H5Z M8 11V7a4 4 0 0 1 8 0v4" />
    </svg>
  );
}

/** A state: its dot (a warning triangle for a failure) and its text. */
function StateMark(props: { color: VoidColor; children: JSX.Element }) {
  return (
    <span class="sf-cmd-state" data-color={props.color}>
      <Show when={props.color === 'error'} fallback={<span class="sf-cmd-state__dot" aria-hidden="true" />}>
        <WarningIcon />
      </Show>
      <span class="sf-cmd-state__text">{props.children}</span>
    </span>
  );
}

/** One row of a group of meters: label, bar, usage, state and reset, each in the card's column for it. */
function UsageRow(props: {
  label: string;
  percent?: number;
  target?: number;
  hint?: string;
  color: VoidColor;
  state?: CardState;
  resetsAt?: number | string | null;
  now: number;
}) {
  const resets = () => localTime(props.resetsAt);
  const used = () => (props.percent === undefined ? undefined : `${Math.round(props.percent)}%`);
  return (
    <div class="sf-meters__meter">
      <span class="sf-meters__label">{props.label}</span>
      <Show when={props.percent !== undefined}>
        <span class="sf-meters__bar" title={props.hint}>
          <void-progress
            value={props.percent}
            max={100}
            prop:target={props.target}
            color={props.color}
            aria-label={`${props.label} ${used()} used`}
          />
        </span>
        <span class="sf-meters__usage">
          <strong>{used()}</strong> used
        </span>
      </Show>
      <Show when={props.state}>
        {(state) => (
          <span class="sf-meters__state">
            <StateMark color={state().color}>{state().text}</StateMark>
          </span>
        )}
      </Show>
      <Show when={resets()}>
        {(r) => (
          <span class="sf-meters__resets" title={r().full}>
            {resetText(props.resetsAt!, r().short, props.now)}
          </span>
        )}
      </Show>
    </div>
  );
}

function UsageGroup(props: { title: string; subtitle?: string; stale?: boolean; children: JSX.Element }) {
  return (
    <div class="sf-meters__group">
      <div class="sf-meters__group-head">
        <span class="sf-meters__title">{props.title}</span>
        <Show when={props.subtitle}>
          <span class="sf-meters__subtitle">{props.subtitle}</span>
        </Show>
        <Show when={props.stale}>
          <void-badge size="sm" variant="outline" color="warning">stale</void-badge>
        </Show>
      </div>
      {props.children}
    </div>
  );
}

/** One bar of a summary. The service supplies every value and text; only the time left is worked out here. */
function MeterRow(props: { meter: SlashCommandMeter; now: number }) {
  const m = () => props.meter;
  return (
    <UsageRow
      label={m().label}
      percent={m().percent}
      target={m().targetPercent}
      hint={meterHint(m())}
      color={completionColor(m().tone)}
      state={meterState(m())}
      resetsAt={m().resetsAt}
      now={props.now}
    />
  );
}

function SummaryBody(props: { summary: SlashCommandSummary }) {
  const now = createNow();
  return (
    <div class="sf-meters">
      <For each={props.summary.groups}>
        {(group: SlashCommandGroup) => (
          <UsageGroup title={group.title} subtitle={group.subtitle} stale={group.stale}>
            <For each={group.meters}>{(meter) => <MeterRow meter={meter} now={now()} />}</For>
          </UsageGroup>
        )}
      </For>
    </div>
  );
}

function WindowRow(props: { window: QuotasWindow; now: number }) {
  const w = () => props.window;
  const state = () => windowState(w());
  return (
    <UsageRow
      label={windowLabel(w())}
      percent={Math.max(0, Math.min(100, Number.isFinite(w().percent) ? w().percent : 0))}
      target={paceTarget(w())}
      hint={formatPaceDelta(w().paceDelta) || undefined}
      color={state()?.color ?? paceColor(w().paceStatus)}
      state={state()}
      resetsAt={w().resetsAt}
      now={props.now}
    />
  );
}

function QuotasBody(props: { result: QuotasResult }) {
  const pools = () => (Array.isArray(props.result.data?.pools) ? props.result.data.pools! : []);
  const now = createNow();
  return (
    <Show when={pools().length > 0} fallback={<div class="sf-command-card__empty">No pools to show.</div>}>
      <div class="sf-meters">
        <For each={pools()}>
          {(pool: QuotasPool) => (
            <UsageGroup title={pool.account} subtitle={providerName(pool.provider)} stale={pool.stale}>
              <For each={pool.windows ?? []}>{(w) => <WindowRow window={w} now={now()} />}</For>
            </UsageGroup>
          )}
        </For>
      </div>
    </Show>
  );
}

interface InlineProps {
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}

type TableBlock = Extract<BlockNode, { type: 'table' }>;

/** A Markdown table as a list of things: what each row is about in bold, and its state with a dot. */
function ListTable(props: InlineProps & { block: TableBlock; label: string }) {
  const isState = (i: number) => /^(state|status)$/i.test(flattenInlines(props.block.headers[i] ?? []).trim());
  const cell = (nodes: InlineNode[]) => (
    <InlineNodes nodes={nodes} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
  );
  const align = (i: number) => (props.block.alignments[i] === 'right' ? 'end' : undefined);
  return (
    <void-table class="sf-command-card__table" stack="30rem" aria-label={props.label}>
      <table>
        <thead>
          <tr>
            <For each={props.block.headers}>
              {(header, i) => (
                <th data-align={align(i())} data-stack={i() === 0 ? 'title' : undefined}>
                  {cell(header)}
                </th>
              )}
            </For>
          </tr>
        </thead>
        <tbody>
          <For each={props.block.rows}>
            {(row) => (
              <tr>
                <For each={row}>
                  {(nodes, i) => (
                    <td data-align={align(i())}>
                      <Show when={isState(i()) && flattenInlines(nodes).trim()} fallback={cell(nodes)}>
                        {(text) => <StateMark color={stateColor(text()) ?? 'default'}>{cell(nodes)}</StateMark>}
                      </Show>
                    </td>
                  )}
                </For>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </void-table>
  );
}

interface Fact {
  label: string;
  value: InlineNode[];
}

/** `**Leader:** node-1` or `**Leader**: node-1` as a label and its value. */
function parseFact(nodes: InlineNode[]): Fact | undefined {
  const [head, ...rest] = nodes;
  if (head?.type !== 'strong') return undefined;
  let label = flattenInlines(head.children).trim();
  const next = rest[0];
  if (label.endsWith(':')) label = label.slice(0, -1).trimEnd();
  else if (next?.type === 'text' && next.value.startsWith(':')) rest[0] = { type: 'text', value: next.value.slice(1) };
  else return undefined;
  if (rest[0]?.type === 'text') rest[0] = { type: 'text', value: rest[0].value.trimStart() };
  return label && flattenInlines(rest).trim() ? { label, value: rest } : undefined;
}

/** The facts of a list in which every item is one; a single one stays as it was written. */
function parseFacts(block: BlockNode): Fact[] | undefined {
  if (block.type !== 'list' || block.ordered || block.items.length < 2) return undefined;
  const facts = block.items.map((item) =>
    item.sublists?.length || item.checked != null ? undefined : parseFact(item.children),
  );
  return facts.every((f) => f !== undefined) ? (facts as Fact[]) : undefined;
}

function FactsGrid(props: InlineProps & { facts: Fact[] }) {
  return (
    <dl class="sf-command-card__facts">
      <For each={props.facts}>
        {(fact) => {
          const value = () => (
            <InlineNodes nodes={fact.value} renderText={props.renderText} renderCode={props.renderCode} onNavigateDeepLink={props.onNavigateDeepLink} />
          );
          return (
            <div>
              <dt>{fact.label}</dt>
              <dd>
                <Show when={stateColor(flattenInlines(fact.value))} fallback={value()}>
                  {(color) => <StateMark color={color()}>{value()}</StateMark>}
                </Show>
              </dd>
            </div>
          );
        }}
      </For>
    </dl>
  );
}

/** The app's icon, or its monogram, as a rounded tile in the place of a sender's avatar. */
export function CommandCardTile(props: { icon?: string; name: string; snapshot?: boolean }) {
  const [failed, setFailed] = createSignal<string>();
  const src = () => {
    const icon = props.icon;
    const safe = props.snapshot ? isOwnOriginIconUrl(icon) : isSafeIconUrl(icon);
    return safe && icon !== failed() ? icon : undefined;
  };
  return (
    <span class="sf-command-card-tile" aria-hidden="true">
      <Show when={src()} fallback={appInitials(props.name)}>
        {(url) => <img src={url()} alt="" referrerpolicy="no-referrer" onError={() => setFailed(url())} />}
      </Show>
    </span>
  );
}

/** A navigation in Scope: unmodified primary clicks only, so Ctrl/Cmd-click still opens a tab. */
function navigateClick(route: string) {
  return (e: MouseEvent) => {
    const bridge = getEntityBridge();
    if (!bridge || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    bridge.navigate(route);
  };
}

const ARMORY_TITLE = 'Equip your Fort';

function ArmoryIcon(props: { app: ArmoryApp }) {
  const [failed, setFailed] = createSignal(false);
  const name = () => armoryAppName(props.app);
  const src = () => (!failed() && isSafeIconUrl(props.app.iconUrl) ? props.app.iconUrl : undefined);
  return (
    <Show
      when={src()}
      fallback={<void-avatar class="sf-armory__avatar" size="sm" initials={appInitials(name())} alt={name()} />}
    >
      {(url) => (
        <img
          class="sf-armory__icon"
          src={url()}
          alt={name()}
          width={32}
          height={32}
          loading="lazy"
          referrerpolicy="no-referrer"
          onError={() => setFailed(true)}
        />
      )}
    </Show>
  );
}

function ArmoryAction(props: { app: ArmoryApp }) {
  const go = (route: string) => getEntityBridge()?.navigate(route);
  return (
    <Switch>
      <Match when={props.app.status === 'installed' && isSafeEntityRoute(props.app.openRoute) && props.app.openRoute}>
        {(route) => (
          <void-button
            size="sm"
            variant="outline"
            class="sf-armory__action"
            aria-label={`Open ${armoryAppName(props.app)}`}
            ref={voidEvents('void-button', { 'void-click': () => go(route()) })}
          >
            Open
          </void-button>
        )}
      </Match>
      <Match when={props.app.status === 'available' && !props.app.compatible}>
        <void-button
          size="sm"
          variant="outline"
          class="sf-armory__action"
          disabled
          title={props.app.incompatibleReason || undefined}
          aria-label={`Equip ${armoryAppName(props.app)} (not compatible)`}
        >
          Equip
        </void-button>
      </Match>
      <Match when={props.app.status === 'available' && isSafeEntityRoute(props.app.installRoute) && props.app.installRoute}>
        {(route) => (
          <void-button
            size="sm"
            variant="filled"
            class="sf-armory__action"
            aria-label={`Equip ${armoryAppName(props.app)}`}
            ref={voidEvents('void-button', { 'void-click': () => go(route()) })}
          >
            Equip
          </void-button>
        )}
      </Match>
    </Switch>
  );
}

function ArmoryRow(props: { app: ArmoryApp }) {
  const app = () => props.app;
  const installed = () => app().status === 'installed';
  const meta = () => [app().author, app().license].filter(Boolean).join(' · ');
  const commands = () => (Array.isArray(app().commands) ? app().commands!.filter((c) => c && c.name) : []);
  return (
    <li class="sf-armory__app" data-app={app().id} data-status={app().status}>
      <div class="sf-armory__figure">
        <ArmoryIcon app={app()} />
      </div>
      <div class="sf-armory__main">
        <div class="sf-armory__identity">
          <span class="sf-armory__name">{armoryAppName(app())}</span>
          <Show when={formatVersion(app().version)}>
            <span class="sf-armory__version">{formatVersion(app().version)}</span>
          </Show>
          <Show when={app().category}>
            <void-badge class="sf-armory__category" size="sm" variant="outline">{app().category}</void-badge>
          </Show>
          <void-badge class="sf-armory__status" size="sm" variant="outline" color={installed() ? 'success' : 'default'}>
            {installed() ? 'Installed' : 'Available'}
          </void-badge>
        </div>
        <Show when={app().tagline}>
          <div class="sf-armory__tagline">{app().tagline}</div>
        </Show>
        <Show when={meta()}>
          <div class="sf-armory__meta">{meta()}</div>
        </Show>
        <Show when={commands().length > 0}>
          <div class="sf-armory__cmds">
            <For each={commands()}>
              {(cmd) => (
                <void-badge
                  class="sf-armory__cmd"
                  size="sm"
                  variant="outline"
                  title={cmd.usage ? `${cmd.usage} — ${cmd.description}` : cmd.description}
                >
                  /{cmd.name}
                </void-badge>
              )}
            </For>
          </div>
        </Show>
        <Show when={app().status === 'available' && !app().compatible && app().incompatibleReason}>
          <div class="sf-armory__reason">{app().incompatibleReason}</div>
        </Show>
      </div>
      <div class="sf-armory__side">
        <ArmoryAction app={app()} />
      </div>
    </li>
  );
}

function ArmoryBody(props: { result: ArmoryResult; query: string; onQuery: (q: string) => void }) {
  const [category, setCategory] = createSignal('');
  const apps = () => (Array.isArray(props.result.apps) ? props.result.apps : []);
  const categories = () =>
    Array.isArray(props.result.categories) ? props.result.categories.filter((c) => typeof c === 'string' && c) : [];
  const shown = createMemo(() => filterArmoryApps(apps(), props.query, category() || undefined));
  const chip = (label: string, value: string) => {
    const pressed = () => category() === value;
    return (
      <void-button
        size="sm"
        variant={pressed() ? 'outline' : 'ghost'}
        class="sf-armory__chip"
        aria-pressed={pressed() ? 'true' : 'false'}
        ref={voidEvents('void-button', { 'void-click': () => setCategory(value) })}
      >
        {label}
      </void-button>
    );
  };
  return (
    <div class="sf-armory">
      <div class="sf-armory__controls">
        <void-input
          class="sf-armory__search"
          size="sm"
          type="search"
          placeholder="Search apps and commands"
          aria-label="Search the Armory"
          prop:value={props.query}
          ref={voidEvents('void-input', { 'void-input': (e) => props.onQuery(e.detail.value ?? '') })}
        />
        <Show when={categories().length > 0}>
          <div class="sf-armory__chips" role="group" aria-label="Categories">
            {chip('All', '')}
            <For each={categories()}>{(c) => chip(c, c)}</For>
          </div>
        </Show>
      </div>
      <Show when={shown().length > 0} fallback={<div class="sf-muted sf-armory__empty">No matching apps.</div>}>
        <ul class="sf-armory__apps">
          <For each={shown()}>{(app) => <ArmoryRow app={app} />}</For>
        </ul>
      </Show>
    </div>
  );
}

/** Refresh and Share to channel on a phone, where the stylesheet shows this in place of their buttons. */
function CardMenu(props: { onRefresh?: () => void; onShare?: () => void; loading?: boolean; sharing?: boolean }) {
  return (
    <void-dropdown-menu
      class="sf-command-card__more"
      ref={voidEvents('void-dropdown-menu', {
        'void-select': (e) => {
          if (e.detail?.value === 'refresh') props.onRefresh?.();
          else if (e.detail?.value === 'share') props.onShare?.();
        },
      })}
    >
      <void-dropdown-menu-trigger>
        <void-button variant="outline" aria-label="More options">
          <svg class="sf-command-card__more-icon" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
            <circle cx="3" cy="8" r="1.5" />
            <circle cx="8" cy="8" r="1.5" />
            <circle cx="13" cy="8" r="1.5" />
          </svg>
        </void-button>
      </void-dropdown-menu-trigger>
      <void-dropdown-menu-content>
        <Show when={props.onRefresh}>
          <void-dropdown-menu-item value="refresh" disabled={props.loading || undefined}>Refresh</void-dropdown-menu-item>
        </Show>
        <Show when={props.onShare}>
          <void-dropdown-menu-item value="share" disabled={props.sharing || props.loading || undefined}>
            Share to channel
          </void-dropdown-menu-item>
        </Show>
      </void-dropdown-menu-content>
    </void-dropdown-menu>
  );
}

export function CommandCard(props: CommandCardProps) {
  const ok = () => (props.result?.ok && props.result.kind !== 'navigate' ? props.result : null);
  /** Nothing found is an answer, not a failure. */
  const notFound = () => (props.result && !props.result.ok && props.result.code === 'not_found' ? props.result : null);
  const error = () => (props.result && !props.result.ok && !notFound() ? props.result : null);
  const armory = () => {
    const r = ok();
    return r?.kind === 'armory' ? r : null;
  };
  /** The meters of a Markdown result; undefined (show the Markdown) without any or when invalid. */
  const summary = createMemo(() => {
    const r = ok();
    return r?.kind === 'markdown' ? parseSummary(r.summary) : undefined;
  });
  const title = () => ok()?.title || (armory() ? ARMORY_TITLE : commandTitle(props.command));
  const route = () => {
    const r = ok();
    const value = summary()?.route ?? (r && r.kind !== 'armory' ? r.route : undefined);
    return isSafeEntityRoute(value) ? value : undefined;
  };
  const storeRoute = () => {
    const value = armory()?.storeRoute;
    return isSafeEntityRoute(value) ? value : undefined;
  };
  /** The search typed in an /armory card; follows the query of each new result. */
  const [query, setQuery] = createSignal('');
  createEffect(
    () => armory()?.query,
    (q) => {
      setQuery(typeof q === 'string' ? q : '');
    },
  );
  const fetched = () => {
    if (props.snapshot) return localTime(props.snapshotAt);
    const r = ok();
    return localTime((r?.kind === 'quotas' ? r.fetchedAt : summary()?.observedAt) ?? props.at);
  };
  const canShare = () => !props.snapshot && !!props.onShare && !!props.result && isShareable(props.result);
  const commandText = () => `/${props.command}${props.args ? ` ${props.args}` : ''}`;

  const renderBlock: RenderBlock = (block) => {
    if (block.type === 'table') return () => <ListTable block={block} label={title()} {...inline()} />;
    const facts = parseFacts(block);
    return facts && (() => <FactsGrid facts={facts} {...inline()} />);
  };
  const inline = (): InlineProps => ({
    renderText: props.renderText,
    renderCode: props.renderCode,
    onNavigateDeepLink: props.onNavigateDeepLink,
  });
  /** A failure has Try again instead, which stays a button on a phone too. */
  const canRefresh = () => !!props.onRefresh && !notFound() && !error();
  const refresh = () => props.onRefresh?.(armory() ? query() : undefined);

  return (
    <div
      class={`sf-command-card${props.snapshot ? ' sf-command-card--snapshot' : ' sf-command-card--ephemeral'}${
        error() ? ' sf-command-card--error' : ''
      }`}
      data-command={props.command}
    >
      <div class="sf-command-card__head">
        <span class="sf-command-card__title" title={commandText()}>{title()}</span>
        <Show when={fetched()}>
          {(f) => (
            <span class="sf-command-card__time" title={f().full}>{f().short}</span>
          )}
        </Show>
        <Show
          when={props.snapshot}
          fallback={
            <span class="sf-command-card__note">
              <LockIcon />
              Only you can see this
            </span>
          }
        >
          <Show when={props.sharedBy}>
            <span class="sf-command-card__note">Shared by {props.sharedBy}</span>
          </Show>
        </Show>
        {props.headerEnd}
      </div>
      <div class="sf-command-card__body">
        <Switch>
          <Match when={props.loading && !props.result}>
            <div class="sf-command-card__loading">
              <void-spinner size="sm" />
              <span class="sf-muted">Running {commandText()}…</span>
            </div>
          </Match>
          <Match when={error()}>
            {(e) => (
              <div class="sf-command-card__error" role="alert">
                <WarningIcon />
                <span>{e().message}</span>
              </div>
            )}
          </Match>
          <Match when={notFound()}>
            {(e) => <div class="sf-command-card__empty">{e().message}</div>}
          </Match>
          <Match when={ok()?.kind === 'quotas' && (ok() as QuotasResult)}>
            {(r) => <QuotasBody result={r()} />}
          </Match>
          <Match when={armory()}>
            {(r) => <ArmoryBody result={r()} query={query()} onQuery={setQuery} />}
          </Match>
          <Match when={summary()}>
            {(s) => <SummaryBody summary={s()} />}
          </Match>
          <Match when={ok()?.kind === 'markdown' && ok()}>
            {(r) => (
              <MarkdownContent
                class="sf-msg__text sf-command-card__md"
                content={(r() as { body: string }).body}
                renderText={props.renderText}
                renderCode={props.renderCode}
                renderBlock={renderBlock}
                onNavigateDeepLink={props.onNavigateDeepLink}
              />
            )}
          </Match>
        </Switch>
      </div>
      <Show when={props.shareError}>
        <div class="sf-command-card__share-error" role="alert">{props.shareError}</div>
      </Show>
      <Show when={route() || storeRoute() || !props.snapshot}>
        <div class="sf-command-card__foot">
          <Show when={route()}>
            {(r) => (
              <void-button variant="outline" class="sf-command-card__open">
                <a class="sf-command-card__route" href={r()} onClick={navigateClick(r())}>
                  Open {props.serviceLabel || title()}
                </a>
              </void-button>
            )}
          </Show>
          <Show when={storeRoute()}>
            {(r) => (
              <void-button variant="outline" class="sf-command-card__open sf-armory__store">
                <a href={r()} onClick={navigateClick(r())}>
                  Open full Armory
                </a>
              </void-button>
            )}
          </Show>
          <Show when={!props.snapshot}>
            <Show when={props.onRefresh && !notFound()}>
              <void-button
                variant="outline"
                class={error() ? 'sf-command-card__retry' : 'sf-command-card__refresh'}
                disabled={props.loading || undefined}
                ref={voidEvents('void-button', { 'void-click': refresh })}
              >
                {error() ? 'Try again' : props.loading && props.result ? 'Refreshing…' : 'Refresh'}
              </void-button>
            </Show>
            <Show when={canShare()}>
              <void-button
                variant="outline"
                class="sf-command-card__share"
                disabled={props.sharing || props.loading || undefined}
                ref={voidEvents('void-button', { 'void-click': () => props.onShare?.() })}
              >
                {props.sharing ? 'Sharing…' : 'Share to channel'}
              </void-button>
            </Show>
            <Show when={canRefresh() || canShare()}>
              <CardMenu
                onRefresh={canRefresh() ? refresh : undefined}
                onShare={canShare() ? () => props.onShare?.() : undefined}
                loading={props.loading}
                sharing={props.sharing}
              />
            </Show>
            <Show when={props.onDismiss}>
              {/* Switch to variant="inverse" once Voidable ships it (wi_250d2570). */}
              <void-button
                variant="outline"
                class="sf-command-card__close"
                ref={voidEvents('void-button', { 'void-click': () => props.onDismiss?.() })}
              >
                Close
              </void-button>
            </Show>
          </Show>
        </div>
      </Show>
    </div>
  );
}

export interface CommandCardRowProps extends CommandCardProps {
  /** Card ID, for tests and the message list. */
  id: string;
}

/** A card only you see, laid out like a message row among the channel's messages. */
export function CommandCardRow(props: CommandCardRowProps) {
  return (
    <div class="sf-msg sf-msg--ephemeral" data-command-card={props.id}>
      <div class="sf-msg__gutter">
        <CommandCardTile icon={props.serviceIcon} name={props.serviceLabel || commandTitle(props.command)} />
      </div>
      <div class="sf-msg__body">
        <CommandCard {...props} />
      </div>
    </div>
  );
}
