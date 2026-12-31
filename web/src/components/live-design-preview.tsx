// SPDX-License-Identifier: Apache-2.0
// The running page of a live design, in a frame on an origin of its own. It runs only while it is on show: closing the
// pane, another design, another channel and the end of the design all end it.
import { Match, Switch, createEffect, createSignal, onCleanup, onSettled } from 'solid-js';
import type { LiveDesignSession } from '@workfort/sharkfin-client';
import { designIcon } from '../lib/live-design';
import { PreviewError, createPreview, endPreview, previewFailure, type Preview, type PreviewProblem } from '../lib/live-preview';
import { voidEvents } from '../lib/void-events';
import { LiveDesignIcon } from './live-design-card';

/** A frame that fails again within this time is not opened again. */
const RETRY_MS = 60_000;
/** The longest time that setTimeout takes. */
const MAX_TIMEOUT = 2 ** 31 - 1;

type State = { preview: Preview } | { problem: PreviewProblem | 'cookie_dropped' } | null;

export interface LiveDesignPreviewProps {
  design: LiveDesignSession;
  connected: boolean;
  /** Says whether the page has gone although nothing said that the design ended. */
  onGone: (gone: boolean) => void;
}

export function LiveDesignPreview(props: LiveDesignPreviewProps) {
  const [state, setState] = createSignal<State>(null);
  let frame: HTMLIFrameElement | undefined;
  let current: Preview | undefined;
  /** What the pane shows now. An answer to an earlier request is for nobody. */
  let turn = 0;
  let ref = '';
  let retriedAt = -Infinity;
  let expiry: ReturnType<typeof setTimeout> | undefined;

  function stop(): void {
    turn++;
    clearTimeout(expiry);
    if (current) endPreview(current.id);
    current = undefined;
  }

  function fail(problem: PreviewProblem | 'cookie_dropped'): void {
    setState({ problem });
    props.onGone(problem === 'gone');
  }

  async function launch(): Promise<void> {
    stop();
    const mine = turn;
    try {
      const preview = await createPreview(ref);
      if (mine !== turn) return endPreview(preview.id);
      current = preview;
      setState({ preview });
      props.onGone(false);
      const left = preview.expiresAt - Date.now();
      if (left > 0 && left < MAX_TIMEOUT) expiry = setTimeout(() => void launch(), left);
    } catch (e) {
      if (mine === turn) fail(e instanceof PreviewError ? e.problem : 'failed');
    }
  }

  createEffect(
    () => ({ next: props.design.previewRef ?? '', connected: props.connected }),
    ({ next, connected }) => {
      if (next !== ref) {
        stop();
        ref = next;
        retriedAt = -Infinity;
        setState(null);
      }
      // A lost connection to Chat leaves a running page alone. One that didn't open gets another try after it.
      const blocked = (s: State) => s !== null && 'problem' in s && s.problem === 'cookie_dropped';
      if (ref && connected && !current && !blocked(state())) void launch();
    },
  );
  onCleanup(stop);

  function onMessage(e: MessageEvent): void {
    const code = current && previewFailure(e, frame?.contentWindow, current.origin);
    if (!code) return;
    if (code === 'cookie_dropped' || code === 'no_access') {
      stop();
      fail(code === 'no_access' ? 'gone' : code);
    } else if (Date.now() - retriedAt > RETRY_MS) {
      // Its ticket or session ran out.
      retriedAt = Date.now();
      void launch();
    } else {
      stop();
      fail('failed');
    }
  }
  // The browser may keep the page to come back to, but not its preview.
  const onHide = () => {
    if (!current) return;
    stop();
    setState(null);
  };
  const onShow = (e: PageTransitionEvent) => {
    if (e.persisted && ref && !current) void launch();
  };
  onSettled(() => {
    window.addEventListener('message', onMessage);
    window.addEventListener('pagehide', onHide);
    window.addEventListener('pageshow', onShow);
    return () => {
      window.removeEventListener('message', onMessage);
      window.removeEventListener('pagehide', onHide);
      window.removeEventListener('pageshow', onShow);
    };
  });

  /** Opens a preview of its own for the tab: a ticket works once. It outlives the pane, until the design ends. */
  async function openTab(): Promise<void> {
    // Now, as browsers block a tab that opens after a wait.
    const tab = window.open('about:blank', '_blank');
    if (!tab) return;
    tab.opener = null;
    try {
      const preview = await createPreview(ref);
      if (tab.closed) endPreview(preview.id);
      else {
        // By a link, as only that can leave out where it came from.
        const link = tab.document.createElement('a');
        link.href = preview.launchUrl;
        link.referrerPolicy = 'no-referrer';
        tab.document.body.append(link);
        link.click();
      }
    } catch (e) {
      tab.close();
      if (e instanceof PreviewError && e.problem !== 'failed') fail(e.problem);
    }
  }

  const preview = () => {
    const s = state();
    return s && 'preview' in s ? s.preview : undefined;
  };
  const problem = () => {
    const s = state();
    return s && 'problem' in s ? s.problem : undefined;
  };

  return (
    <Switch fallback={<div class="sf-design-view__empty"><LiveDesignIcon icon={designIcon(props.design, undefined)} /></div>}>
      <Match when={preview()} keyed>
        {(p) => (
          // Its own origin keeps it from this page. It can't take the window away or open others.
          <iframe
            class="sf-design-view__page"
            sandbox="allow-scripts allow-same-origin allow-forms allow-modals allow-downloads allow-pointer-lock"
            referrerpolicy="no-referrer"
            src={p.launchUrl}
            title={props.design.title}
            ref={(el: HTMLIFrameElement) => (frame = el)}
          />
        )}
      </Match>
      <Match when={problem() === 'cookie_dropped'}>
        <div class="sf-design-view__empty">
          <div class="sf-design-view__note">
            <p>Your browser blocked the preview here. Open it in a new tab instead.</p>
            <void-button variant="outline" ref={voidEvents('void-button', { 'void-click': () => void openTab() })}>
              Open in new tab
            </void-button>
          </div>
        </div>
      </Match>
      <Match when={problem() === 'unavailable'}>
        <div class="sf-design-view__empty">
          <p class="sf-design-view__note">Live web previews are not enabled on this Fort. Ask an admin to turn them on.</p>
        </div>
      </Match>
      <Match when={problem() === 'gone'}>
        <div class="sf-design-view__empty"><p class="sf-design-view__note">This page is no longer running.</p></div>
      </Match>
    </Switch>
  );
}
