// SPDX-License-Identifier: Apache-2.0
// The result of a slash command: only visible to you (with Refresh, Share to channel and Dismiss),
// or a snapshot shared to the channel (message metadata `command_card`). /armory ("Equip your Fort")
// is always only visible to you.
import { createEffect, createMemo, createSignal, For, Match, onCleanup, Show, Switch } from 'solid-js';
import { formatFullTimestamp, formatLocalizedTimestamp } from '../lib/date';
import { getEntityBridge, isSafeEntityRoute } from '../lib/entities';
import {
  appInitials,
  armoryAppName,
  completionColor,
  filterArmoryApps,
  formatPaceDelta,
  formatTimeLeft,
  formatVersion,
  isSafeIconUrl,
  isShareable,
  paceColor,
  paceTarget,
  parseSummary,
  toIsoUtc,
  windowLabel,
  type ArmoryApp,
  type ArmoryResult,
  type QuotasPool,
  type QuotasResult,
  type QuotasWindow,
  type SlashCommandGroup,
  type SlashCommandMeter,
  type SlashCommandResult,
  type SlashCommandSummary,
} from '../lib/commands';
import type { DeepLinkTarget } from '../lib/deeplink';
import { voidEvents } from '../lib/void-events';
import { MarkdownContent, type RenderCode, type RenderText } from './markdown-content';

export interface CommandCardProps {
  /** Command name without the slash. */
  command: string;
  args?: string;
  result?: SlashCommandResult;
  loading?: boolean;
  /** A shared snapshot: no controls, labelled with when it was fetched. */
  snapshot?: boolean;
  snapshotAt?: string;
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

/** `resets in 3 hours 12 minutes ·`, or `reset` once it has passed; the local time follows. */
function resetLead(resetsAt: number | string, now: number): string {
  const left = formatTimeLeft(new Date(resetsAt).getTime() - now);
  return left ? `resets in ${left} ·` : 'reset';
}

/** The time now, every 30 seconds: keeps the time left to each reset right while a card stays on screen. */
function createNow(): () => number {
  const [now, setNow] = createSignal(Date.now());
  const clock = setInterval(() => setNow(Date.now()), 30_000);
  onCleanup(() => clearInterval(clock));
  return now;
}

/** One bar of a summary. The service supplies every value and text; only the time left is worked out here. */
function MeterRow(props: { meter: SlashCommandMeter; now: number }) {
  const m = () => props.meter;
  const color = () => completionColor(m().tone);
  const percent = () => (m().percent === undefined ? '' : `${Math.round(m().percent!)}%`);
  const resets = () => localTime(m().resetsAt);
  return (
    <div class="sf-meters__meter" data-tone={m().tone}>
      <div class="sf-meters__meter-head">
        <span class="sf-meters__label">{m().label}</span>
        <Show when={m().detail || percent()}>
          {(text) => <span class={`sf-meters__detail sf-meters__detail--${color()}`}>{text()}</span>}
        </Show>
        <void-spacer />
        <Show when={resets()}>
          {(r) => (
            <span class="sf-meters__resets" title={r().full}>
              <span class="sf-meters__resets-part">{resetLead(m().resetsAt!, props.now)}</span>{' '}
              <span class="sf-meters__resets-part">{r().short}</span>
            </span>
          )}
        </Show>
      </div>
      <Show when={m().percent !== undefined}>
        <void-progress
          class="sf-meters__bar"
          size="sm"
          value={m().percent}
          max={100}
          prop:target={m().targetPercent}
          color={color()}
          aria-label={[m().label, m().detail || percent()].filter(Boolean).join(' ')}
        />
      </Show>
    </div>
  );
}

function GroupBlock(props: { group: SlashCommandGroup; now: number }) {
  return (
    <div class="sf-meters__group">
      <div class="sf-meters__group-head">
        <span class="sf-meters__title">{props.group.title}</span>
        <Show when={props.group.subtitle}>
          <span class="sf-meters__subtitle">{props.group.subtitle}</span>
        </Show>
        <Show when={props.group.stale}>
          <void-badge size="sm" variant="outline" color="warning">stale</void-badge>
        </Show>
      </div>
      <For each={props.group.meters}>{(meter) => <MeterRow meter={meter} now={props.now} />}</For>
    </div>
  );
}

function SummaryBody(props: { summary: SlashCommandSummary }) {
  const now = createNow();
  return (
    <div class="sf-meters">
      <For each={props.summary.groups}>{(group) => <GroupBlock group={group} now={now()} />}</For>
    </div>
  );
}

function WindowRow(props: { window: QuotasWindow; now: number }) {
  const w = () => props.window;
  const percent = () => Math.max(0, Math.min(100, Number.isFinite(w().percent) ? w().percent : 0));
  const resets = () => localTime(w().resetsAt);
  const delta = () => formatPaceDelta(w().paceDelta);
  return (
    <div class="sf-quotas__window" data-pace={w().paceStatus ?? undefined}>
      <div class="sf-quotas__window-head">
        <span class="sf-quotas__label">{windowLabel(w())}</span>
        <span class="sf-quotas__percent">{Math.round(percent())}%</span>
        <Show when={delta()}>
          <span class={`sf-quotas__delta sf-quotas__delta--${paceColor(w().paceStatus)}`}>{delta()}</span>
        </Show>
        <void-spacer />
        <Show when={resets()}>
          {(r) => (
            <span class="sf-quotas__resets" title={r().full}>
              <span class="sf-quotas__resets-part">{resetLead(w().resetsAt!, props.now)}</span>{' '}
              <span class="sf-quotas__resets-part">{r().short}</span>
            </span>
          )}
        </Show>
      </div>
      <void-progress
        class="sf-quotas__bar"
        size="sm"
        value={percent()}
        max={100}
        prop:target={paceTarget(w())}
        color={paceColor(w().paceStatus)}
        aria-label={`${windowLabel(w())} ${Math.round(percent())}% used`}
      />
    </div>
  );
}

function PoolBlock(props: { pool: QuotasPool; now: number }) {
  return (
    <div class="sf-quotas__pool">
      <div class="sf-quotas__pool-head">
        <span class="sf-quotas__provider">{props.pool.provider}</span>
        <span class="sf-quotas__account">{props.pool.account}</span>
        <Show when={props.pool.stale}>
          <void-badge size="sm" variant="outline" color="warning">stale</void-badge>
        </Show>
      </div>
      <For each={props.pool.windows ?? []}>{(w) => <WindowRow window={w} now={props.now} />}</For>
    </div>
  );
}

function QuotasBody(props: { result: QuotasResult }) {
  const pools = () => (Array.isArray(props.result.data?.pools) ? props.result.data.pools! : []);
  const now = createNow();
  return (
    <div class="sf-quotas">
      <Show when={pools().length > 0} fallback={<div class="sf-muted sf-quotas__empty">No pools to show.</div>}>
        <For each={pools()}>{(pool) => <PoolBlock pool={pool} now={now()} />}</For>
      </Show>
    </div>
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

export function CommandCard(props: CommandCardProps) {
  const ok = () => (props.result?.ok && props.result.kind !== 'navigate' ? props.result : null);
  const error = () => (props.result && !props.result.ok ? props.result : null);
  const armory = () => {
    const r = ok();
    return r?.kind === 'armory' ? r : null;
  };
  /** The meters of a Markdown result; undefined (show the Markdown) without any or when invalid. */
  const summary = createMemo(() => {
    const r = ok();
    return r?.kind === 'markdown' ? parseSummary(r.summary) : undefined;
  });
  const title = () => ok()?.title || (armory() ? ARMORY_TITLE : undefined);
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
    return localTime(r?.kind === 'quotas' ? r.fetchedAt : summary()?.observedAt);
  };
  const canShare = () => !props.snapshot && !!props.onShare && !!props.result && isShareable(props.result);
  const commandText = () => `/${props.command}${props.args ? ` ${props.args}` : ''}`;

  return (
    <div
      class={`sf-command-card${props.snapshot ? ' sf-command-card--snapshot' : ' sf-command-card--ephemeral'}${
        error() ? ' sf-command-card--error' : ''
      }`}
      data-command={props.command}
    >
      <div class="sf-command-card__head">
        <code class="sf-command-card__command">{commandText()}</code>
        <Show when={title()}>
          <span class="sf-command-card__title">{title()}</span>
        </Show>
        <void-spacer />
        <Show when={fetched()}>
          {(f) => (
            <span class="sf-command-card__time" title={f().full}>
              {props.snapshot ? `Snapshot · ${f().short}` : f().short}
            </span>
          )}
        </Show>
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
                <void-badge size="sm" variant="outline" color="error">{e().code}</void-badge>
                <span>{e().message}</span>
              </div>
            )}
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
          <Show when={!props.snapshot}>
            <span class="sf-command-card__note">Only visible to you</span>
          </Show>
          <Show when={route()}>
            {(r) => (
              <a
                class="sf-command-card__route"
                href={r()}
                onClick={navigateClick(r())}
              >
                Open
              </a>
            )}
          </Show>
          <Show when={storeRoute()}>
            {(r) => (
              <void-button size="sm" variant="ghost" class="sf-command-card__route sf-armory__store">
                <a href={r()} onClick={navigateClick(r())}>
                  Open full Armory
                </a>
              </void-button>
            )}
          </Show>
          <void-spacer />
          <Show when={!props.snapshot}>
            <Show when={props.onRefresh}>
              <void-button
                size="sm"
                variant="ghost"
                class="sf-command-card__refresh"
                disabled={props.loading || undefined}
                ref={voidEvents('void-button', { 'void-click': () => props.onRefresh?.(armory() ? query() : undefined) })}
              >
                {props.loading && props.result ? 'Refreshing…' : 'Refresh'}
              </void-button>
            </Show>
            <Show when={canShare()}>
              <void-button
                size="sm"
                variant="ghost"
                class="sf-command-card__share"
                disabled={props.sharing || props.loading || undefined}
                ref={voidEvents('void-button', { 'void-click': () => props.onShare?.() })}
              >
                {props.sharing ? 'Sharing…' : 'Share to channel'}
              </void-button>
            </Show>
            <Show when={props.onDismiss}>
              <void-button
                size="sm"
                variant="ghost"
                class="sf-command-card__dismiss"
                ref={voidEvents('void-button', { 'void-click': () => props.onDismiss?.() })}
              >
                Dismiss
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
        <void-avatar class="sf-msg__avatar" initials="/" alt="Slash command" size="md" />
      </div>
      <div class="sf-msg__body">
        <CommandCard {...props} />
      </div>
    </div>
  );
}
