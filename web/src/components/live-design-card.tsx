// SPDX-License-Identifier: Apache-2.0
import { Match, Show, Switch, createEffect } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Attachment } from '@workfort/sharkfin-client';
import { cardSubtitle, designIcon, designStatus, type DesignIcon, type DesignStatus } from '../lib/live-design';
import { voidEvents } from '../lib/void-events';
import type { LiveDesignStore } from '../stores/live-designs';

export function LiveDesignIcon(props: { icon: DesignIcon }) {
  return (
    <svg
      class="sf-design-icon"
      data-icon={props.icon}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.75"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <Switch>
        <Match when={props.icon === 'model'}>
          <path d="M12 2.8 20 7.4v9.2l-8 4.6-8-4.6V7.4Z M4 7.4l8 4.6 8-4.6 M12 12v9.2" />
        </Match>
        <Match when={props.icon === 'board'}>
          <path d="M5.5 3.5h13a2 2 0 0 1 2 2v13a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2v-13a2 2 0 0 1 2-2Z M9 9h6v6H9Z M12 3.5V9 M12 15v5.5 M3.5 12H9 M15 12h5.5" />
        </Match>
        <Match when={props.icon === 'page'}>
          <path d="M4.5 4.5h15a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2v-11a2 2 0 0 1 2-2Z M2.5 9h19 M5.6 6.8h.01 M8.2 6.8h.01" />
        </Match>
        <Match when={props.icon === 'image'}>
          <path d="M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z M8.5 8a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3Z M4 18.5l5-5 3.5 3.5 3-3 5 5" />
        </Match>
      </Switch>
    </svg>
  );
}

/** A dot that is green only while the design is live. The words beside it say the same. */
export function LiveDesignDot(props: { status: DesignStatus }) {
  return <span class="sf-design-dot" data-live={props.status === 'Live' ? '' : undefined} aria-hidden="true" />;
}

export interface LiveDesignCardProps {
  id: string;
  designs: LiveDesignStore;
  /** The files of the message: every revision so far is one of them. */
  attachments?: Attachment[];
  /** Goes to the design's channel, for a card that is shown elsewhere. */
  onSelectChannel?: (channel: string) => void;
  /** Shown while the design isn't known. */
  fallback: JSX.Element;
}

/** The message that announces a live design. */
export function LiveDesignCard(props: LiveDesignCardProps) {
  const design = () => props.designs.get(props.id);
  createEffect(
    () => (design() ? null : props.id),
    (missing) => {
      if (missing) props.designs.ensure(missing);
    },
  );
  const file = () => {
    const d = design();
    return d && (props.attachments?.find((a) => a.id === d.attachmentId) ?? props.designs.fileOf(d) ?? props.attachments?.[0]);
  };
  // For the menu of the pane, which has no message to look at.
  createEffect(
    () => props.attachments?.find((a) => a.id === design()?.attachmentId),
    (a) => {
      if (a) props.designs.rememberFile(a.id, { contentType: a.contentType, filename: a.filename });
    },
  );
  return (
    <Show when={design()} fallback={props.fallback}>
      {(d) => (
        <div class="sf-design-card" data-design={d().id}>
          <span class="sf-design-card__icon">
            <LiveDesignIcon icon={designIcon(d(), file())} />
          </span>
          <span class="sf-design-card__text">
            <span class="sf-design-card__title" title={d().title}>{d().title}</span>
            <span class="sf-design-card__status">
              <LiveDesignDot status={designStatus(d(), props.designs.connected())} />
              <span>{cardSubtitle(d(), props.designs.connected())}</span>
            </span>
          </span>
          <Show when={props.designs.shown()?.id !== d().id}>
            <void-button
              class="sf-design-card__open"
              size="sm"
              variant="outline"
              ref={voidEvents('void-button', {
                'void-click': () => {
                  props.designs.show(d());
                  props.onSelectChannel?.(d().channel);
                },
              })}
            >
              Open
            </void-button>
          </Show>
        </div>
      )}
    </Show>
  );
}
