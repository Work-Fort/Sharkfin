// SPDX-License-Identifier: Apache-2.0
import { For, Show, createSignal, onCleanup, onSettled } from 'solid-js';
import type { Webhook } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { changeFailure } from '../lib/mention-names';
import { voidEvents } from '../lib/void-events';
import { ConfirmDialog, Problem, type Confirmation } from './settings-parts';

const BAD_URL = 'Enter a valid http:// or https:// URL.';
const FORMATS = [
  { value: 'proto', label: 'Standard' },
  { value: 'legacy', label: 'Legacy JSON' },
];
const DEFAULT_FORMAT = 'proto';

/** The URL without spaces around it, or null when nothing can be sent to it. */
function webhookUrl(typed: string): string | null {
  const url = typed.trim();
  return /^https?:\/\//i.test(url) && URL.canParse(url) ? url : null;
}

/** The server's own reason, such as who may not have webhooks. */
const failure = (err: unknown) => changeFailure(err, '').trim();

/** The signed-in user's own webhooks. The server decides who may add and change them. */
export function WebhooksSettings() {
  const [hooks, setHooks] = createSignal<Webhook[] | null>(null);
  const [loadError, setLoadError] = createSignal('');
  const [url, setUrl] = createSignal('');
  const [format, setFormat] = createSignal(DEFAULT_FORMAT);
  const [adding, setAdding] = createSignal(false);
  const [urlError, setUrlError] = createSignal('');
  const [addError, setAddError] = createSignal('');
  const [status, setStatus] = createSignal('');
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  let gone = false;
  let loads = 0;
  async function load() {
    const mine = ++loads;
    try {
      const list = await getClient().listWebhooks();
      if (gone || mine !== loads) return;
      setHooks(list);
      setLoadError('');
    } catch {
      if (!gone && mine === loads) setLoadError('Could not load webhooks.');
    }
  }
  const reload = () => void load();
  onSettled(() => {
    reload();
    getClient().on('reconnect', reload);
  });
  onCleanup(() => {
    gone = true;
    getClient().off('reconnect', reload);
  });

  async function add() {
    if (adding()) return;
    setStatus('');
    setAddError('');
    const target = webhookUrl(url());
    if (!target) {
      setUrlError(BAD_URL);
      return;
    }
    setAdding(true);
    try {
      await getClient().registerWebhook(target, format());
      setUrl('');
      setFormat(DEFAULT_FORMAT);
      setStatus('Webhook added.');
    } catch (err) {
      setAddError(failure(err));
    } finally {
      setAdding(false);
    }
    // After a failure too: it may have been added although the answer was lost.
    if (!gone) await load();
  }

  async function changeFormat(hook: Webhook, to: string) {
    setStatus('');
    await getClient().setWebhookFormat(hook.id, to);
    await load();
    setStatus('Webhook format updated.');
  }

  function askDelete(hook: Webhook) {
    setAsked({
      title: 'Delete webhook?',
      text: `Stop sending callbacks to ${hook.url}.`,
      action: 'Delete webhook',
      run: async () => {
        setStatus('');
        try {
          await getClient().deleteWebhook(hook.id);
        } catch (err) {
          throw new Error(failure(err));
        }
        await load();
        setStatus('Webhook deleted.');
      },
    });
  }

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">Webhooks</h4>
      <div class="sf-settings__desc">Send HTTP POST callbacks for your account events.</div>
      <Problem text={addError()} />
      <div class="sf-settings__grid sf-settings__grid--wide">
        <void-field label="Webhook URL" error={urlError() || undefined}>
          <void-input
            size="sm"
            type="url"
            name="webhook_url"
            placeholder="https://example.com/webhook"
            value={url()}
            ref={voidEvents('void-input', {
              'void-input': (e) => {
                setUrl(e.detail.value);
                setUrlError('');
              },
            })}
          />
        </void-field>
        <void-field label="Payload format">
          <void-select
            size="sm"
            aria-label="Payload format"
            value={format()}
            ref={voidEvents('void-select', { 'void-change': (e) => setFormat(e.detail.value) })}
          >
            <select value={format()} disabled={adding()}>
              <For each={FORMATS}>{(f) => <option value={f.value}>{f.label}</option>}</For>
            </select>
          </void-select>
        </void-field>
      </div>
      <void-button
        class="sf-settings__choice"
        size="sm"
        variant="filled"
        disabled={adding() || undefined}
        ref={voidEvents('void-button', { 'void-click': () => void add() })}
      >
        Add webhook
      </void-button>

      <Problem text={loadError()} />
      <div class="sf-settings__desc sf-groups__status" role="status">
        {status()}
      </div>
      <Show when={!hooks() && !loadError()}>
        <div class="sf-muted" role="status">Loading webhooks…</div>
      </Show>
      <Show when={hooks()?.length === 0}>
        <div class="sf-muted">No webhooks configured.</div>
      </Show>
      <div class="sf-directory__list" role="list" aria-label="Webhooks">
        <For each={hooks() ?? []} keyed={(h) => h.id}>
          {(hook) => (
            <WebhookRow hook={hook()} onFormat={(to) => changeFormat(hook(), to)} onDelete={() => askDelete(hook())} />
          )}
        </For>
      </div>
      <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
    </void-stack>
  );
}

function WebhookRow(props: { hook: Webhook; onFormat: (format: string) => Promise<void>; onDelete: () => void }) {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');

  async function change(select: HTMLElement & { value: string }, to: string) {
    const saved = props.hook.format;
    if (busy() || to === saved) return;
    setBusy(true);
    setError('');
    try {
      await props.onFormat(to);
    } catch (err) {
      // The select already shows the refused choice; put the saved one back.
      select.value = saved;
      setError(failure(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div class="sf-directory__row" role="listitem" data-webhook={props.hook.url}>
      <span class="sf-directory__text">
        <span class="sf-directory__name">{props.hook.url}</span>
      </span>
      <span class="sf-directory__actions">
        <void-select
          size="sm"
          aria-label={`Payload format: ${props.hook.url}`}
          value={props.hook.format}
          ref={voidEvents('void-select', {
            'void-change': (e) => void change(e.currentTarget as HTMLElement & { value: string }, e.detail.value),
          })}
        >
          <select value={props.hook.format} disabled={busy()}>
            <For each={FORMATS}>{(f) => <option value={f.value}>{f.label}</option>}</For>
          </select>
        </void-select>
        <void-button
          size="sm"
          variant="outline"
          aria-label={`Delete ${props.hook.url}`}
          ref={voidEvents('void-button', { 'void-click': () => props.onDelete() })}
        >
          Delete
        </void-button>
      </span>
      <Show when={error()}>
        <div class="sf-directory__problem">
          <Problem text={error()} />
        </div>
      </Show>
    </div>
  );
}
