// SPDX-License-Identifier: Apache-2.0
// A 3D model in the large view of its message. Loaded when a model is first opened.
import { Match, Switch, createSignal, onCleanup, onSettled } from 'solid-js';
import type { Attachment } from '@workfort/sharkfin-client';
import { loadModelViewer } from '../lib/model-poster';
import type { ModelFormat } from '../lib/models';
import { domEvent } from '../lib/void-events';
import type { RefreshLink } from './attachments';
import { DocumentFailed, Loading, fetchBytes } from './document-viewer';

type Load = { state: 'loading' } | { state: 'failed'; text: string; retry: boolean } | { state: 'ready'; data: ArrayBuffer };

function problem(code: string): string {
  switch (code) {
    // The model is here already: it is the reader of STEP files that didn't load.
    case 'FETCH_FAILED':
      return "The 3D view couldn't be loaded.";
    case 'WEBGL_UNAVAILABLE':
      return "This browser can't show 3D models: it has no WebGL 2.";
    case 'EMPTY_MODEL':
      return 'There is nothing to show in this model.';
    default:
      return "This model couldn't be shown. The file may be damaged.";
  }
}

export interface ModelContentProps {
  attachment: Attachment;
  format: ModelFormat;
  refreshLink?: RefreshLink;
  /** Saves the file, for the Download offered when it can't be shown. */
  onDownload: () => void;
}

/** One model in 3D. It exists only while its slide is on show, so there is never more than one WebGL context. */
export function ModelContent(props: ModelContentProps) {
  const [load, setLoad] = createSignal<Load>({ state: 'loading' });
  let disposed = false;
  onCleanup(() => (disposed = true));

  async function start(): Promise<void> {
    setLoad({ state: 'loading' });
    let next: Load;
    try {
      const [data] = await Promise.all([fetchBytes(props.attachment, props.refreshLink), loadModelViewer()]);
      next = { state: 'ready', data };
    } catch {
      next = { state: 'failed', text: "This file couldn't be loaded.", retry: true };
    }
    if (!disposed) setLoad(next);
  }
  onSettled(() => void start());

  const failure = () => {
    const l = load();
    return l.state === 'failed' ? l : undefined;
  };
  const data = () => {
    const l = load();
    return l.state === 'ready' ? l.data : undefined;
  };
  return (
    <Switch fallback={<Loading label={`Loading ${props.attachment.filename}`} />}>
      <Match when={failure()}>
        {(f) => <DocumentFailed text={f().text} onRetry={f().retry ? () => void start() : undefined} onDownload={props.onDownload} />}
      </Match>
      <Match when={data()}>
        {(model) => (
          <void-model-viewer
            class="sf-model-viewer"
            format={props.format}
            aria-label={`${props.attachment.filename} in 3D`}
            prop:model={model()}
            ref={domEvent('void-error', (e) => {
              const { code } = e.detail;
              // The view comes back by itself after the browser took its context away.
              if (code !== 'CONTEXT_LOST') setLoad({ state: 'failed', text: problem(code), retry: code === 'FETCH_FAILED' });
            })}
          >
            <void-model-viewer-actions>
              <button type="button" data-action="wireframe">
                Wireframe
              </button>
              <button type="button" data-action="reset">
                Reset view
              </button>
            </void-model-viewer-actions>
          </void-model-viewer>
        )}
      </Match>
    </Switch>
  );
}
