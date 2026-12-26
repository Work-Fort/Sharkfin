// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import type { AttachmentShare } from '@workfort/sharkfin-client';
import { formatLocalizedTimestamp } from '../lib/date';
import { voidEvents } from '../lib/void-events';
import type { AttachmentShares } from '../stores/attachment-shares';

const EXPIRIES = [
  { seconds: 5 * 60, label: '5 minutes' },
  { seconds: 3600, label: '1 hour' },
  { seconds: 24 * 3600, label: '24 hours' },
  { seconds: 7 * 24 * 3600, label: '7 days' },
  { seconds: 30 * 24 * 3600, label: '30 days' },
  { seconds: 90 * 24 * 3600, label: '90 days' },
];
const DEFAULT_EXPIRY = 24 * 3600;
const COPIED_MS = 1500;

/** The public link of one file: to copy, and for those who may share it, to make, replace and revoke. */
export function ShareLinkDialog(props: { shares: AttachmentShares }) {
  const [share, setShare] = createSignal<AttachmentShare | null>(null);
  /** The link on show was made in this dialog. */
  const [fresh, setFresh] = createSignal(false);
  const [ttl, setTtl] = createSignal(DEFAULT_EXPIRY);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [copied, setCopied] = createSignal(false);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  /** Counts the times the dialog opened or closed: an answer for an earlier file is dropped. */
  let session = 0;
  onCleanup(() => {
    session++;
    clearTimeout(copiedTimer);
  });

  async function run(action: () => Promise<void>, failed: string): Promise<void> {
    const mine = session;
    setBusy(true);
    setError('');
    try {
      await action();
    } catch (err) {
      if (mine === session) setError(err instanceof Error ? err.message : failed);
    } finally {
      if (mine === session) setBusy(false);
    }
  }
  /** Shows what an action found, unless the dialog has moved on. */
  function showing<T>(result: Promise<T>, apply: (value: T) => void): Promise<void> {
    const mine = session;
    return result.then((value) => {
      if (mine === session) apply(value);
    });
  }

  createEffect(
    () => props.shares.target()?.id,
    (id) => {
      session++;
      setShare(null);
      setFresh(false);
      setTtl(DEFAULT_EXPIRY);
      setError('');
      setCopied(false);
      setBusy(false);
      if (id) void run(() => showing(props.shares.load(id), setShare), "Couldn't look up the public link.");
    },
  );

  function create(replace: boolean): void {
    const id = props.shares.target()?.id;
    if (!id || busy()) return;
    void run(
      () =>
        showing(props.shares.create(id, ttl(), replace), (made) => {
          setShare(made.share);
          setFresh(made.created);
          setCopied(false);
        }),
      "Couldn't create the link.",
    );
  }
  function revoke(): void {
    const id = props.shares.target()?.id;
    if (!id || busy()) return;
    void run(() => showing(props.shares.revoke(id), setShare), "Couldn't revoke the link.");
  }
  async function copy(url: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(url);
    } catch {
      setError("Couldn't copy the link. Select it and copy it yourself.");
      return;
    }
    setError('');
    setCopied(true);
    clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => setCopied(false), COPIED_MS);
  }

  /** Links have no public address, or this one was looked up while they had none. */
  const unconfigured = () => props.shares.unconfigured() || share()?.link?.url === '';

  const expiry = (label: string) => (
    <void-field label={label}>
      <void-select
        aria-label={label}
        value={String(ttl())}
        ref={voidEvents('void-select', { 'void-change': (e) => setTtl(Number(e.detail.value) || DEFAULT_EXPIRY) })}
      >
        <select value={String(ttl())} disabled={busy()}>
          <For each={EXPIRIES}>{(e) => <option value={String(e.seconds)}>{e.label}</option>}</For>
        </select>
      </void-select>
    </void-field>
  );

  return (
    <void-dialog
      size="md"
      class="sf-share-dialog"
      open={!!props.shares.target() || undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.shares.close() })}
    >
      <void-dialog-title>Public link</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <div class="sf-share-dialog__file">{props.shares.target()?.filename}</div>
          <Show when={unconfigured()}>
            <void-alert color="warning">
              <void-alert-description>
                {props.shares.canConfigure()
                  ? "Public links aren't set up yet: this server has no public address for them. Set one in Settings → Server → Public Link Address."
                  : 'Public links are not enabled on this server.'}
              </void-alert-description>
            </void-alert>
          </Show>
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <Show when={share()} fallback={<Show when={busy()}><div class="sf-settings__desc" role="status">Looking for a public link…</div></Show>}>
            <Show when={unconfigured() && share()?.link}>
              {(link) => (
                <div class="sf-settings__desc" role="status">
                  This file has a public link from before (expires{' '}
                  <time datetime={link().expiresAt}>{formatLocalizedTimestamp(link().expiresAt)}</time>). It can't be copied
                  now{share()?.canShare ? ', but you can revoke it' : ''}.
                </div>
              )}
            </Show>
            <Show
              when={!unconfigured() && share()?.link}
              fallback={
                <Show
                  when={!unconfigured() && share()?.canShare}
                  fallback={
                    <Show when={!unconfigured()}>
                      <div class="sf-settings__desc">This file has no public link any more.</div>
                    </Show>
                  }
                >
                  <div class="sf-settings__desc">
                    Anyone with the link can open this file without signing in, until the link expires or is revoked.
                  </div>
                  {expiry('Expires after')}
                </Show>
              }
            >
              {(link) => (
                <>
                  <div class="sf-settings__desc" role="status">
                    {fresh() ? 'Public link created' : 'An active public link already exists'} (expires{' '}
                    <time datetime={link().expiresAt}>{formatLocalizedTimestamp(link().expiresAt)}</time>). Anyone with it can
                    open this file without signing in.
                  </div>
                  <div class="sf-share-dialog__link">
                    <void-input aria-label="Public link" readonly value={link().url} />
                    <void-button variant="filled" ref={voidEvents('void-button', { 'void-click': () => void copy(link().url) })}>
                      {copied() ? 'Copied' : 'Copy link'}
                    </void-button>
                  </div>
                  <Show when={share()?.canShare}>
                    <div class="sf-share-dialog__replace">
                      {expiry('New expiry')}
                      <void-button
                        variant="outline"
                        disabled={busy() || undefined}
                        ref={voidEvents('void-button', { 'void-click': () => create(true) })}
                      >
                        Replace link
                      </void-button>
                    </div>
                    <div class="sf-settings__desc">Replacing makes a new link; the current one stops working.</div>
                  </Show>
                </>
              )}
            </Show>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <Show when={share()?.canShare && share()?.link}>
          <void-button
            variant="outline"
            color="error"
            disabled={busy() || undefined}
            ref={voidEvents('void-button', { 'void-click': () => revoke() })}
          >
            Revoke
          </void-button>
        </Show>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.shares.close() })}>
          Close
        </void-button>
        <Show when={!unconfigured() && share()?.canShare && !share()?.link}>
          <void-button
            variant="filled"
            disabled={busy() || undefined}
            ref={voidEvents('void-button', { 'void-click': () => create(false) })}
          >
            Create link
          </void-button>
        </Show>
      </void-dialog-actions>
    </void-dialog>
  );
}
