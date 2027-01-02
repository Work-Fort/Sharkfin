// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createMemo, createSignal, onSettled } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { ServiceCard } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { parseInAppPermalink, type DeepLinkTarget } from '../lib/deeplink';
import { getEntityBridge } from '../lib/entities';
import { CARD_ROWS, heightOfLines, safeCardUrl } from '../lib/service-card';
import { domEvent } from '../lib/void-events';
import { MarkdownContent, type RenderCode, type RenderText } from './markdown-content';

/** Lines of a comment shown before "Show more". */
const COMMENT_LINES = 8;

const CIRCLE = 'M3 12a9 9 0 1 0 18 0a9 9 0 0 0 -18 0';
/** The icons that pkg/daemon/service_card.go allows, as Tabler draws them (MIT). Tabler has no spool: that is its disc. */
const ICONS: Record<string, string> = {
  alert_triangle:
    'M12 9v4 M10.363 3.591l-8.106 13.534a1.914 1.914 0 0 0 1.636 2.871h16.214a1.914 1.914 0 0 0 1.636 -2.87l-8.106 -13.536a1.914 1.914 0 0 0 -3.274 0z M12 16h.01',
  check_circle: `${CIRCLE} M9 12l2 2l4 -4`,
  x_circle: `${CIRCLE} M10 10l4 4m0 -4l-4 4`,
  clock: `${CIRCLE} M12 7v5l3 3`,
  git_merge:
    'M7 18m-2 0a2 2 0 1 0 4 0a2 2 0 1 0 -4 0 M7 6m-2 0a2 2 0 1 0 4 0a2 2 0 1 0 -4 0 M17 12m-2 0a2 2 0 1 0 4 0a2 2 0 1 0 -4 0 M7 8l0 8 M7 8a4 4 0 0 0 4 4h4',
  inbox: 'M4 4m0 2a2 2 0 0 1 2 -2h12a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-12a2 2 0 0 1 -2 -2z M4 13h3l3 3h4l3 -3h3',
  info: `${CIRCLE} M12 9h.01 M11 12h1v4h1`,
  lock_open:
    'M5 11m0 2a2 2 0 0 1 2 -2h10a2 2 0 0 1 2 2v6a2 2 0 0 1 -2 2h-10a2 2 0 0 1 -2 -2z M12 16m-1 0a1 1 0 1 0 2 0a1 1 0 1 0 -2 0 M8 11v-5a4 4 0 0 1 8 0',
  paperclip:
    'M15 7l-6.5 6.5a1.5 1.5 0 0 0 3 3l6.5 -6.5a3 3 0 0 0 -6 -6l-6.5 6.5a4.5 4.5 0 0 0 9 9l6.5 -6.5',
  // Two thin lines: the design's pause sign everywhere.
  pause_circle: 'M9 6v12 M15 6v12',
  play: 'M7 4v16l13 -8z',
  printer:
    'M17 17h2a2 2 0 0 0 2 -2v-4a2 2 0 0 0 -2 -2h-14a2 2 0 0 0 -2 2v4a2 2 0 0 0 2 2h2 M17 9v-4a2 2 0 0 0 -2 -2h-6a2 2 0 0 0 -2 2v4 M7 13m0 2a2 2 0 0 1 2 -2h6a2 2 0 0 1 2 2v4a2 2 0 0 1 -2 2h-6a2 2 0 0 1 -2 -2z',
  rocket:
    'M4 13a8 8 0 0 1 7 7a6 6 0 0 0 3 -5a9 9 0 0 0 6 -8a3 3 0 0 0 -3 -3a9 9 0 0 0 -8 6a6 6 0 0 0 -5 3 M7 14a6 6 0 0 0 -3 6a6 6 0 0 0 6 -3 M15 9m-1 0a1 1 0 1 0 2 0a1 1 0 1 0 -2 0',
  server:
    'M3 4m0 3a3 3 0 0 1 3 -3h12a3 3 0 0 1 3 3v2a3 3 0 0 1 -3 3h-12a3 3 0 0 1 -3 -3z M3 12m0 3a3 3 0 0 1 3 -3h12a3 3 0 0 1 3 3v2a3 3 0 0 1 -3 3h-12a3 3 0 0 1 -3 -3z M7 8l0 .01 M7 16l0 .01',
  spool: `${CIRCLE} M12 12m-1 0a1 1 0 1 0 2 0a1 1 0 1 0 -2 0 M7 12a5 5 0 0 1 5 -5 M12 17a5 5 0 0 0 5 -5`,
  wrench: 'M7 10h3v-3l-3.5 -3.5a6 6 0 0 1 8 8l6 6a2 2 0 0 1 -3 3l-6 -6a6 6 0 0 1 -8 -8l3.5 3.5',
};
ICONS.circle_check = ICONS.check_circle!;
ICONS.circle_x = ICONS.x_circle!;

const TONES = new Set(['info', 'success', 'warning', 'danger', 'accent']);
/** A tone that this version doesn't know is neutral. */
const toneOf = (tone?: string) => (tone && TONES.has(tone) ? tone : 'neutral');

function CardIcon(props: { icon?: string }) {
  const path = () => (props.icon && Object.hasOwn(ICONS, props.icon) ? ICONS[props.icon] : undefined);
  return (
    <Show when={path()}>
      {(d) => (
        <svg
          class="sf-service-icon"
          data-icon={props.icon}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <path d={d()} />
        </svg>
      )}
    </Show>
  );
}

/** The icon on a round tint of its color. */
function CardBadge(props: { icon?: string; tone?: string }) {
  return (
    <span class="sf-service-badge" data-tone={toneOf(props.tone)} aria-hidden="true">
      <CardIcon icon={props.icon} />
    </span>
  );
}

/** The line under a heading. Where its parts don't fit beside each other, each has a line of its own, without the dot. */
function CardSubtitle(props: { text: string }) {
  return (
    <div class="sf-service-card__subtitle sf-service-card__parts">
      <For each={props.text.split(' · ')}>
        {(part, i) => (
          <span>
            <Show when={i() > 0}><span class="sf-service-card__dot"> · </span></Show>
            {part}
          </span>
        )}
      </For>
    </div>
  );
}

type Navigate = ((target: DeepLinkTarget) => void) | undefined;

/** A link of a card: chat's own addresses open in chat, other paths in Scope, and https ones in a new tab. */
function CardLink(props: { href: string; onNavigate: Navigate; class?: string; title?: string; children: JSX.Element }) {
  const outside = () => !props.href.startsWith('/');
  return (
    <a
      href={props.href}
      class={props.class}
      title={props.title}
      target={outside() ? '_blank' : undefined}
      rel={outside() ? 'noopener noreferrer' : undefined}
      // Native, as for in-app links in markdown-content: a non-Solid ancestor's listener sees the click after this one.
      ref={domEvent('click', (e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        const target = props.onNavigate ? parseInAppPermalink(props.href) : null;
        if (target) {
          e.preventDefault();
          props.onNavigate!(target);
          return;
        }
        const bridge = outside() ? undefined : getEntityBridge();
        if (!bridge) return;
        e.preventDefault();
        bridge.navigate(props.href);
      })}
    >
      {props.children}
    </a>
  );
}

function CardButton(props: { card: ServiceCard; onNavigate: Navigate }) {
  const href = () => safeCardUrl(props.card.action?.url);
  return (
    <Show when={props.card.action?.label ? href() : null}>
      {(url) => (
        <void-button class="sf-service-card__action" variant="outline" size="sm">
          <CardLink href={url()} onNavigate={props.onNavigate}>{props.card.action!.label}</CardLink>
        </void-button>
      )}
    </Show>
  );
}

function CardNotice(props: { card: ServiceCard }) {
  return (
    <Show when={props.card.notice?.text}>
      {(text) => (
        <div class="sf-service-card__notice" data-tone={toneOf(props.card.notice!.tone)}>
          <CardIcon icon={props.card.notice!.icon} />
          <span>{text()}</span>
        </div>
      )}
    </Show>
  );
}

function CardRows(props: { card: ServiceCard; onNavigate: Navigate }) {
  const [all, setAll] = createSignal(false);
  const items = () => props.card.items ?? [];
  const shown = () => (all() ? items() : items().slice(0, CARD_ROWS));
  const more = () => items().length - shown().length + Math.max(0, props.card.itemsOverflowCount ?? 0);
  const href = () => safeCardUrl(props.card.action?.url);
  return (
    <Show when={items().length > 0 || more() > 0}>
      <ul class="sf-service-card__rows">
        <For each={shown()}>
          {(item) => (
            <li class="sf-service-card__row" data-tone={toneOf(item.tone)}>
              <CardIcon icon={item.icon} />
              <span class="sf-service-card__row-label">{item.label}</span>
              <Show when={item.actionLabel ? safeCardUrl(item.url) : null}>
                {(url) => (
                  <CardLink class="sf-service-card__link" href={url()} onNavigate={props.onNavigate}>{item.actionLabel}</CardLink>
                )}
              </Show>
            </li>
          )}
        </For>
        <Show when={more() > 0}>
          <li class="sf-service-card__row">
            <Switch fallback={<span class="sf-service-card__muted">{more()} more</span>}>
              <Match when={href()}>
                {(url) => (
                  <CardLink class="sf-service-card__link" href={url()} onNavigate={props.onNavigate}>{more()} more</CardLink>
                )}
              </Match>
              <Match when={items().length > shown().length}>
                <button type="button" class="sf-service-card__link" onClick={() => setAll(true)}>{more()} more</button>
              </Match>
            </Switch>
          </li>
        </Show>
      </ul>
    </Show>
  );
}

/** Its content, cut after COMMENT_LINES whole lines until the reader opens it. */
function CutText(props: { children: JSX.Element }) {
  let box!: HTMLDivElement;
  let content!: HTMLDivElement;
  const [cut, setCut] = createSignal<number | null>(null);
  const [open, setOpen] = createSignal(false);
  // The keyboard reached a link below the cut: show it.
  const onFocusIn = domEvent('focusin', (e) => {
    if (cut() == null || open()) return;
    const target = (e.target as Element).getBoundingClientRect();
    if (target.bottom - content.getBoundingClientRect().top <= cut()! + 1) return;
    box.scrollTop = 0;
    setOpen(true);
  });
  onSettled(() => {
    if (typeof ResizeObserver === 'undefined') return;
    // Also calls back once at the start, before the first paint.
    const observer = new ResizeObserver(() => setCut(heightOfLines(content, COMMENT_LINES)));
    observer.observe(content);
    return () => observer.disconnect();
  });
  return (
    <>
      <div
        ref={box}
        class="sf-service-card__cut"
        data-cut={cut() != null && !open() ? '' : undefined}
        style={cut() != null && !open() ? { 'max-height': `${cut()}px` } : undefined}
      >
        <div
          ref={(el) => {
            content = el;
            onFocusIn(el);
          }}
        >
          {props.children}
        </div>
      </div>
      <Show when={cut() != null}>
        <button
          type="button"
          class="sf-service-card__link sf-service-card__more"
          aria-expanded={open() ? 'true' : 'false'}
          onClick={() => setOpen((v) => !v)}
        >
          {open() ? 'Show less' : 'Show more'}
        </button>
      </Show>
    </>
  );
}

export interface ServiceCardViewProps {
  card: ServiceCard;
  /** Draw the text and code of the card's Markdown. Its other texts are plain. */
  renderText: RenderText;
  renderCode: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}

/**
 * The read-only card of a message from a service. It knows nothing about the service: everything on it is in the card.
 * All texts are text nodes, and only `markdown` goes through the Markdown renderer, which makes no HTML of it.
 */
export function ServiceCardView(props: ServiceCardViewProps) {
  const card = () => props.card;
  const actorName = () => card().actor?.displayName || card().actor?.username || '';
  const slimUrl = createMemo(() => safeCardUrl(card().action?.url));
  const slimRow = () => (
    <>
      <CardBadge icon={card().icon} tone={card().tone} />
      <span class="sf-service-slim__title">{card().title}</span>
      <Show when={card().contextLabel}>
        <span class="sf-service-slim__context">{card().contextLabel}</span>
      </Show>
    </>
  );
  return (
    <div class="sf-service-card-box">
      <Switch>
        <Match when={card().layout === 'slim'}>
          <Show when={slimUrl()} fallback={<div class="sf-service-slim" title={card().title}>{slimRow()}</div>}>
            {(url) => (
              <CardLink class="sf-service-slim" href={url()} title={card().title} onNavigate={props.onNavigateDeepLink}>
                {slimRow()}
              </CardLink>
            )}
          </Show>
        </Match>
        <Match when={card().layout === 'comment'}>
          <div class="sf-service-card" data-layout="comment">
            <div class="sf-service-card__head">
              <void-avatar
                class="sf-service-card__avatar"
                color="auto"
                color-key={card().actor?.username || actorName()}
                initials={initialsFor(actorName())}
                alt=""
                size="md"
              />
              <div class="sf-service-card__heading">
                <div class="sf-service-card__title">
                  {actorName()}
                  <Show when={card().actor?.verb}>{(verb) => <span class="sf-service-card__verb"> {verb()}</span>}</Show>
                </div>
                <Show when={card().subtitle}>
                  <div class="sf-service-card__subtitle sf-service-card__work" title={card().subtitle}>{card().subtitle}</div>
                </Show>
              </div>
            </div>
            <Show when={card().markdown?.trim()}>
              <CutText>
                <div class="sf-msg__text">
                  <MarkdownContent
                    content={card().markdown!}
                    renderText={props.renderText}
                    renderCode={props.renderCode}
                    onNavigateDeepLink={props.onNavigateDeepLink}
                  />
                </div>
              </CutText>
            </Show>
            <CardNotice card={card()} />
            <CardRows card={card()} onNavigate={props.onNavigateDeepLink} />
            <Show when={card().action || card().refLabel}>
              <div class="sf-service-card__foot">
                <CardButton card={card()} onNavigate={props.onNavigateDeepLink} />
                <Show when={card().refLabel}>
                  <span class="sf-service-card__muted">{card().refLabel}</span>
                </Show>
              </div>
            </Show>
          </div>
        </Match>
        {/* Also a layout that this version doesn't know. */}
        <Match when={true}>
          <div class="sf-service-card" data-layout="full">
            <div class="sf-service-card__head">
              <CardBadge icon={card().icon} tone={card().tone} />
              <div class="sf-service-card__heading">
                <div class="sf-service-card__title">{card().title}</div>
                <Show when={card().subtitle}>{(text) => <CardSubtitle text={text()} />}</Show>
              </div>
              <CardButton card={card()} onNavigate={props.onNavigateDeepLink} />
            </div>
            <Show when={card().summary}>
              <div class="sf-service-card__summary">{card().summary}</div>
            </Show>
            <Show when={card().detail}>
              <div class="sf-service-card__muted">{card().detail}</div>
            </Show>
            <CardNotice card={card()} />
            <CardRows card={card()} onNavigate={props.onNavigateDeepLink} />
          </div>
        </Match>
      </Switch>
    </div>
  );
}
