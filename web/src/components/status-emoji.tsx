// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createSignal } from 'solid-js';
import type { UserStatus } from '@workfort/sharkfin-client';
import { formatUntil } from '../lib/date';
import { domEvent } from '../lib/void-events';
import { LazyTooltip } from './lazy-tooltip';

/** The emoji of a status by itself. A custom one whose picture is gone leaves nothing. */
export function StatusGlyph(props: { status: Pick<UserStatus, 'emoji' | 'customEmojiUrl' | 'customEmojiStillUrl'>; onFailed?: () => void }) {
  const [failed, setFailed] = createSignal(false);
  createEffect(
    () => props.status.customEmojiUrl,
    () => void setFailed(false),
    { defer: true },
  );
  return (
    <Show when={props.status.customEmojiUrl && !failed()} fallback={<>{props.status.emoji ?? ''}</>}>
      <picture class="sf-status-emoji__picture">
        <Show when={props.status.customEmojiStillUrl}>
          {(still) => <source media="(prefers-reduced-motion: reduce)" srcset={still()} />}
        </Show>
        <img
          src={props.status.customEmojiUrl}
          alt=""
          draggable="false"
          ref={domEvent('error', () => {
            setFailed(true);
            props.onFailed?.();
          })}
        />
      </picture>
    </Show>
  );
}

/** The emoji after someone's name. Its tooltip says the rest of the status, also on keyboard focus. */
export function StatusEmoji(props: { status?: UserStatus; /** False: no tooltip yet. Default true. */ ready?: boolean }) {
  const [failedUrl, setFailedUrl] = createSignal('');
  const shown = () => {
    const s = props.status;
    return s && (s.emoji || (s.customEmojiUrl && s.customEmojiUrl !== failedUrl())) ? s : undefined;
  };
  const until = () => {
    const at = shown()?.expiresAt;
    return at ? `Until ${formatUntil(at)}` : undefined;
  };
  return (
    <Show when={shown()}>
      {(status) => (
        <LazyTooltip ready={props.ready ?? true} text={status().text || until() || ''} detail={status().text ? until() : undefined}>
          <span
            class="sf-status-emoji"
            role="img"
            tabindex={0}
            aria-label={['Status', status().text || status().emoji].filter(Boolean).join(': ')}
          >
            <StatusGlyph status={status()} onFailed={() => setFailedUrl(status().customEmojiUrl ?? '')} />
          </span>
        </LazyTooltip>
      )}
    </Show>
  );
}
