// SPDX-License-Identifier: Apache-2.0
// The result of a slash command: only visible to you (with Refresh, Share to channel and Dismiss),
// or a snapshot shared to the channel (message metadata `command_card`).
import { For, Match, Show, Switch } from 'solid-js';
import { formatFullTimestamp, formatLocalizedTimestamp } from '../lib/date';
import { getEntityBridge, isSafeEntityRoute } from '../lib/entities';
import {
  formatPaceDelta,
  isShareable,
  paceColor,
  paceTarget,
  toIsoUtc,
  windowLabel,
  type QuotasPool,
  type QuotasResult,
  type QuotasWindow,
  type SlashCommandResult,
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
  onRefresh?: () => void;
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

function WindowRow(props: { window: QuotasWindow }) {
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
              resets {r().short}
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

function PoolBlock(props: { pool: QuotasPool }) {
  return (
    <div class="sf-quotas__pool">
      <div class="sf-quotas__pool-head">
        <span class="sf-quotas__provider">{props.pool.provider}</span>
        <span class="sf-quotas__account">{props.pool.account}</span>
        <Show when={props.pool.stale}>
          <void-badge size="sm" variant="outline" color="warning">stale</void-badge>
        </Show>
      </div>
      <For each={props.pool.windows ?? []}>{(w) => <WindowRow window={w} />}</For>
    </div>
  );
}

function QuotasBody(props: { result: QuotasResult }) {
  const pools = () => (Array.isArray(props.result.data?.pools) ? props.result.data.pools! : []);
  return (
    <div class="sf-quotas">
      <Show when={pools().length > 0} fallback={<div class="sf-muted sf-quotas__empty">No pools to show.</div>}>
        <For each={pools()}>{(pool) => <PoolBlock pool={pool} />}</For>
      </Show>
    </div>
  );
}

export function CommandCard(props: CommandCardProps) {
  const ok = () => (props.result?.ok && props.result.kind !== 'navigate' ? props.result : null);
  const error = () => (props.result && !props.result.ok ? props.result : null);
  const title = () => ok()?.title;
  const route = () => {
    const r = ok()?.route;
    return isSafeEntityRoute(r) ? r : undefined;
  };
  const fetched = () => {
    if (props.snapshot) return localTime(props.snapshotAt);
    const r = ok();
    return r?.kind === 'quotas' ? localTime(r.fetchedAt) : null;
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
      <Show when={route() || !props.snapshot}>
        <div class="sf-command-card__foot">
          <Show when={!props.snapshot}>
            <span class="sf-command-card__note">Only visible to you</span>
          </Show>
          <Show when={route()}>
            {(r) => (
              <a
                class="sf-command-card__route"
                href={r()}
                onClick={(e: MouseEvent) => {
                  const bridge = getEntityBridge();
                  if (!bridge || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                  e.preventDefault();
                  bridge.navigate(r());
                }}
              >
                Open
              </a>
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
                ref={voidEvents('void-button', { 'void-click': () => props.onRefresh?.() })}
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
