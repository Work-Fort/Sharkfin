// SPDX-License-Identifier: Apache-2.0
// The pane beside the conversation (above it on a phone) that shows a live design, and the handle that sizes it.
import { For, Show, createEffect, createSignal, onCleanup, onSettled } from 'solid-js';
import type { LiveDesignSession } from '@workfort/sharkfin-client';
import {
  PANE_HEIGHT_KEY,
  PANE_WIDTH_KEY,
  designIcon,
  designStatus,
  fileFromHeaders,
  loadPaneSize,
  menuSubtitle,
  savePaneSize,
} from '../lib/live-design';
import { domEvent, voidEvents } from '../lib/void-events';
import type { LiveDesignStore } from '../stores/live-designs';
import type { RefreshLink } from './attachments';
import { LiveDesignDot, LiveDesignIcon } from './live-design-card';
import { LiveDesignViewer } from './live-design-viewer';

const PHONE = '(max-width: 640px)';
/** What an arrow key moves the handle by, in pixels. */
const STEP = 24;
/** Less than this is a browser bar and not a keyboard. */
const MIN_KEYBOARD_PX = 120;

export interface LiveDesignPaneProps {
  design: LiveDesignSession;
  designs: LiveDesignStore;
  refreshLink?: RefreshLink;
}

export function LiveDesignPane(props: LiveDesignPaneProps) {
  let pane: HTMLElement | undefined;
  const query = typeof window.matchMedia === 'function' ? window.matchMedia(PHONE) : undefined;
  const [phone, setPhone] = createSignal(Boolean(query?.matches));
  const [full, setFull] = createSignal(false);
  /** For the handle's value: the pane's share of the room in percent. */
  const [share, setShare] = createSignal(50);

  const box = () => pane?.parentElement ?? undefined;
  const sizeOf = (r: DOMRect) => (phone() ? r.height : r.width);

  // The sizes are custom properties of the box around the pane and the conversation, whose grid keeps them in bounds.
  function setSize(px: number): void {
    box()?.style.setProperty(phone() ? '--sf-design-height' : '--sf-design-width', `${Math.round(px)}px`);
  }

  /** Saves the size the pane really got. */
  function saveSize(): void {
    if (pane) savePaneSize(phone() ? PANE_HEIGHT_KEY : PANE_WIDTH_KEY, sizeOf(pane.getBoundingClientRect()));
  }

  onSettled(() => {
    const parent = box();
    const width = loadPaneSize(PANE_WIDTH_KEY);
    const height = loadPaneSize(PANE_HEIGHT_KEY);
    if (width) parent?.style.setProperty('--sf-design-width', `${width}px`);
    if (height) parent?.style.setProperty('--sf-design-height', `${height}px`);

    const onQuery = () => setPhone(Boolean(query?.matches));
    query?.addEventListener?.('change', onQuery);

    const measure = () => {
      if (!pane || !parent || full()) return;
      const all = sizeOf(parent.getBoundingClientRect());
      if (all > 0) setShare(Math.round((100 * sizeOf(pane.getBoundingClientRect())) / all));
    };
    const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
    if (pane) ro?.observe(pane);

    // A phone's keyboard covers the page without resizing it. The design gives way, not the conversation.
    const vv = window.visualViewport;
    const onKeyboard = () => {
      const covered = vv && vv.scale < 1.05 ? window.innerHeight - vv.height : 0;
      const open = phone() && covered > MIN_KEYBOARD_PX;
      parent?.style.setProperty('--sf-keyboard', open ? `${Math.round(covered)}px` : '0px');
      // The browser moved the page up to show the message box, which is in view by itself now.
      if (open && window.scrollY > 0) window.scrollTo(0, 0);
    };
    vv?.addEventListener('resize', onKeyboard);
    onKeyboard();

    return () => {
      query?.removeEventListener?.('change', onQuery);
      ro?.disconnect();
      vv?.removeEventListener('resize', onKeyboard);
      for (const name of ['--sf-design-width', '--sf-design-height', '--sf-keyboard']) parent?.style.removeProperty(name);
    };
  });

  // ---- The handle ------------------------------------------------------------

  let stopDrag: (() => void) | undefined;
  onCleanup(() => stopDrag?.());

  function startDrag(e: PointerEvent): void {
    if (e.button !== 0 || !pane) return;
    e.preventDefault();
    stopDrag?.();
    const handle = e.currentTarget as HTMLElement;
    const vertical = phone();
    const start = sizeOf(pane.getBoundingClientRect());
    const from = vertical ? e.clientY : e.clientX;
    // In right-to-left text the pane is on the left.
    const sign = vertical || getComputedStyle(pane).direction === 'rtl' ? 1 : -1;
    // Keeps the drag when the pointer is over the frame of a web page.
    handle.setPointerCapture?.(e.pointerId);
    handle.toggleAttribute('data-dragging', true);
    const move = (ev: PointerEvent) => setSize(start + sign * ((vertical ? ev.clientY : ev.clientX) - from));
    const end = () => {
      stopDrag?.();
      saveSize();
    };
    handle.addEventListener('pointermove', move);
    handle.addEventListener('pointerup', end);
    handle.addEventListener('pointercancel', end);
    stopDrag = () => {
      stopDrag = undefined;
      handle.toggleAttribute('data-dragging', false);
      handle.removeEventListener('pointermove', move);
      handle.removeEventListener('pointerup', end);
      handle.removeEventListener('pointercancel', end);
    };
  }

  function onHandleKey(e: KeyboardEvent): void {
    if (!pane) return;
    const rtl = getComputedStyle(pane).direction === 'rtl';
    const grow = phone() ? 'ArrowDown' : rtl ? 'ArrowRight' : 'ArrowLeft';
    const shrink = phone() ? 'ArrowUp' : rtl ? 'ArrowLeft' : 'ArrowRight';
    if (e.key !== grow && e.key !== shrink) return;
    e.preventDefault();
    setSize(sizeOf(pane.getBoundingClientRect()) + (e.key === grow ? STEP : -STEP));
    saveSize();
  }

  // ---- Full screen -----------------------------------------------------------

  // The top layer, so that it also covers the shell around Chat. The pane stays where it is in the page: the 3D view
  // keeps its camera. Not the Fullscreen API, which phones don't have for elements.
  createEffect(full, (on) => {
    if (!pane) return;
    if (on) {
      pane.setAttribute('popover', 'manual');
      pane.showPopover?.();
    } else if (pane.hasAttribute('popover')) {
      pane.hidePopover?.();
      pane.removeAttribute('popover');
    }
  }, { defer: true });
  const onEscape = (e: KeyboardEvent) => {
    if (e.key === 'Escape' && full() && !e.defaultPrevented) setFull(false);
  };
  onSettled(() => {
    document.addEventListener('keydown', onEscape);
    return () => document.removeEventListener('keydown', onEscape);
  });

  // ---- Which design ----------------------------------------------------------

  const [menuOpen, setMenuOpen] = createSignal(false);
  let menuEl: HTMLElement | undefined;
  /** Learns what kind of files the designs are whose messages aren't loaded, for their icons. */
  function learnFiles(): void {
    for (const d of props.designs.inChannel()) {
      const id = d.kind === 'artifact' && !props.designs.fileOf(d) ? d.attachmentId : undefined;
      if (!id) continue;
      void (async () => {
        try {
          const url = (await props.refreshLink?.(id, 'attachment', { proxy: true }))?.url;
          const res = url ? await fetch(url, { method: 'HEAD', credentials: 'same-origin' }) : undefined;
          if (res?.ok) props.designs.rememberFile(id, fileFromHeaders(res.headers));
        } catch {
          // It keeps the icon of a model.
        }
      })();
    }
  }
  /** The design whose page has gone although nothing said that the design ended. */
  const [gone, setGone] = createSignal('');
  const status = () => (gone() === props.design.id ? 'Ended' : designStatus(props.design, props.designs.connected()));
  const several = () => props.designs.inChannel().length > 1;
  const title = () => <span class="sf-design-pane__title" title={props.design.title}>{props.design.title}</span>;
  /** On a phone, full screen has only the design, its name and status, and the way back. */
  const bare = () => full() && phone();

  return (
    <>
      <div
        class="sf-design-handle"
        role="separator"
        tabindex={0}
        aria-label="Resize panels"
        aria-orientation={phone() ? 'horizontal' : 'vertical'}
        aria-valuenow={share()}
        aria-valuemin={0}
        aria-valuemax={100}
        ref={[domEvent('pointerdown', startDrag), domEvent('keydown', onHandleKey)]}
      />
      <section
        class="sf-design-pane"
        data-full={full() ? '' : undefined}
        aria-label={props.design.title}
        ref={(el: HTMLElement) => (pane = el)}
      >
        <div class="sf-design-pane__head">
          <Show when={several() && !bare()} fallback={title()}>
            <void-dropdown-menu
              class="sf-design-menu"
              align="start"
              ref={[
                (el: HTMLElement) => (menuEl = el),
                voidEvents('void-dropdown-menu', {
                  'void-open': () => {
                    setMenuOpen(true);
                    learnFiles();
                    // There was no item to focus yet when it opened.
                    requestAnimationFrame(() => menuEl?.querySelector<HTMLElement>('void-dropdown-menu-item')?.focus());
                  },
                  'void-close': () => setMenuOpen(false),
                  'void-select': (e) => {
                    const next = props.designs.get(e.detail.value);
                    if (next) props.designs.show(next);
                  },
                }),
              ]}
            >
              <void-dropdown-menu-trigger>
                <void-button class="sf-design-menu__button" size="sm" variant="ghost">
                  {title()}
                  <svg class="sf-design-menu__chevron" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="m4 6 4 4 4-4" />
                  </svg>
                </void-button>
              </void-dropdown-menu-trigger>
              <void-dropdown-menu-content class="sf-design-menu__list">
                <Show when={menuOpen()}>
                  <For each={props.designs.inChannel()} keyed={(d) => d.id}>
                    {(d) => (
                      <void-dropdown-menu-item
                        class="sf-design-menu__item"
                        value={d().id}
                        aria-current={d().id === props.design.id ? 'true' : undefined}
                      >
                        <LiveDesignIcon icon={designIcon(d(), props.designs.fileOf(d()))} />
                        <span class="sf-design-menu__text">
                          <span class="sf-design-menu__title">{d().title}</span>
                          <span class="sf-design-menu__status">
                            <LiveDesignDot status={designStatus(d(), props.designs.connected())} />
                            <span>{menuSubtitle(d(), props.designs.connected())}</span>
                          </span>
                        </span>
                        <Show when={d().id === props.design.id}>
                          <svg class="sf-design-menu__check" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                            <path d="m3 8.5 3.2 3.2L13 5" />
                          </svg>
                        </Show>
                      </void-dropdown-menu-item>
                    )}
                  </For>
                </Show>
              </void-dropdown-menu-content>
            </void-dropdown-menu>
          </Show>
          <span class="sf-design-pane__status" role="status">
            <LiveDesignDot status={status()} />
            {status()}
          </span>
          <void-spacer />
          <void-button
            class="sf-design-pane__button"
            size="sm"
            variant="ghost"
            aria-label={full() ? 'Exit full screen' : 'Full screen'}
            title={full() ? 'Exit full screen' : 'Full screen'}
            ref={voidEvents('void-button', { 'void-click': () => setFull((on) => !on) })}
          >
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d={full() ? 'M6 2.5V6H2.5 M10 2.5V6h3.5 M6 13.5V10H2.5 M10 13.5V10h3.5' : 'M2.5 6V2.5H6 M10 2.5h3.5V6 M13.5 10v3.5H10 M6 13.5H2.5V10'} />
            </svg>
          </void-button>
          <Show when={!bare()}>
            <void-button
              class="sf-design-pane__button"
              size="sm"
              variant="ghost"
              aria-label="Close"
              title="Close"
              ref={voidEvents('void-button', { 'void-click': () => props.designs.close(props.design) })}
            >
              <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" aria-hidden="true">
                <path d="m3.5 3.5 9 9 M12.5 3.5l-9 9" />
              </svg>
            </void-button>
          </Show>
        </div>
        <void-divider />
        <Show when={props.design.id} keyed>
          {(id) => (
            <LiveDesignViewer
              design={props.design}
              designs={props.designs}
              refreshLink={props.refreshLink}
              onGone={(on) => setGone((was) => (on ? id : was === id ? '' : was))}
            />
          )}
        </Show>
      </section>
    </>
  );
}
