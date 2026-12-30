// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import type { ApiKey, CreatedApiKey } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { formatLocalizedTimestamp } from '../lib/date';
import { changeFailure } from '../lib/mention-names';
import { voidEvents } from '../lib/void-events';
import { ConfirmDialog, Problem, ShowMore, type Confirmation } from './settings-parts';

const KEYS_SHOWN = 50;
const COPIED_MS = 1500;
const DAY_MS = 24 * 3600 * 1000;
/** The server wants a scope for each key, and takes others than this one only from a super admin. */
const DEFAULT_SCOPES = 'agent-build';
const DEFAULT_NAME = 'API key';
const NEVER = '0';
/** In days. */
const EXPIRIES = [
  { value: '7', label: '7 days' },
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '365', label: '1 year' },
  { value: NEVER, label: 'Never' },
];
const DEFAULT_EXPIRY = '90';

type KeyState = 'Active' | 'Expired' | 'Revoked';
const BADGES = { Active: 'success', Expired: 'warning', Revoked: 'default' } as const;

function stateOf(key: ApiKey): KeyState {
  if (key.revokedAt) return 'Revoked';
  return key.expiresAt && Date.parse(key.expiresAt) <= Date.now() ? 'Expired' : 'Active';
}

/** API keys, for people with manage_roles: their own and everyone's. The server decides who may make and revoke which. */
export function ApiKeysSettings(props: { currentUsername: string }) {
  const [keys, setKeys] = createSignal<ApiKey[] | null>(null);
  const [loadError, setLoadError] = createSignal('');
  const [everyone, setEveryone] = createSignal(false);
  const [query, setQuery] = createSignal('');
  const [limit, setLimit] = createSignal(KEYS_SHOWN);
  const [name, setName] = createSignal('');
  /** Who the new key is for, or null for the signed-in user. */
  const [principal, setPrincipal] = createSignal<string | null>(null);
  const [scopes, setScopes] = createSignal(DEFAULT_SCOPES);
  const [expiry, setExpiry] = createSignal(DEFAULT_EXPIRY);
  const [creating, setCreating] = createSignal(false);
  const [createError, setCreateError] = createSignal('');
  /** The key just made, until its owner has put the secret away. */
  const [created, setCreated] = createSignal<CreatedApiKey | null>(null);
  const [status, setStatus] = createSignal('');
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  let gone = false;
  let loads = 0;
  async function load(all = everyone()) {
    const mine = ++loads;
    try {
      const list = await getClient().listApiKeys(all ? undefined : props.currentUsername);
      if (gone || mine !== loads) return;
      setKeys(list);
      setLoadError('');
    } catch (err) {
      if (!gone && mine === loads) setLoadError(changeFailure(err, 'The API keys could not be loaded.'));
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

  function showOf(all: boolean) {
    setEveryone(all);
    setKeys(null);
    setLimit(KEYS_SHOWN);
    return load(all);
  }

  const found = createMemo(() => {
    const q = query().trim().toLowerCase();
    return (keys() ?? []).filter((k) => [k.name, k.principal, k.keyPrefix, ...(k.scopes ?? [])].some((v) => v.toLowerCase().includes(q)));
  });
  /** The keys that work come first, and then the newest. */
  const sorted = createMemo(() =>
    [...found()].sort(
      (a, b) =>
        Number(stateOf(b) === 'Active') - Number(stateOf(a) === 'Active') || Date.parse(b.createdAt) - Date.parse(a.createdAt),
    ),
  );

  async function create() {
    if (creating()) return;
    setCreating(true);
    setCreateError('');
    setStatus('');
    const owner = principal()?.trim() ?? props.currentUsername;
    let all = everyone();
    try {
      const days = Number(expiry());
      const made = await getClient().createApiKey({
        name: name().trim() || DEFAULT_NAME,
        principal: owner,
        scopes: scopes().split(',').map((s) => s.trim()).filter(Boolean),
        expiresAt: days ? new Date(Date.now() + days * DAY_MS) : undefined,
      });
      if (gone) return;
      setCreated(made);
      setName('');
      setPrincipal(null);
      setScopes(DEFAULT_SCOPES);
      setQuery('');
      // Where the new key is to be seen.
      all ||= owner !== props.currentUsername;
    } catch (err) {
      setCreateError(changeFailure(err, 'The API key could not be created.'));
    } finally {
      setCreating(false);
    }
    // After a failure too: the key may exist although its answer was lost.
    if (gone) return;
    await (all === everyone() ? load() : showOf(all));
  }

  function askRevoke(key: ApiKey) {
    setAsked({
      title: `Revoke ${key.name}?`,
      text: `Whatever signs in as ${key.principal} with the key ${key.keyPrefix}… is signed out at once and can't use it again. This can't be undone.`,
      action: 'Revoke key',
      run: async () => {
        setStatus('');
        try {
          await getClient().revokeApiKey(key.id);
        } catch (err) {
          throw new Error(changeFailure(err, 'The API key could not be revoked.'));
        }
        if (created()?.id === key.id) setCreated(null);
        await load();
        setStatus(`Revoked ${key.name}.`);
      },
    });
  }

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">API keys</h4>
      <div class="sf-settings__desc">
        A program with an API key signs in as the key's user and can do all that they can, so treat it like a password.
        Scopes don't limit a key: they add what the server's policy gives those groups.
      </div>
      <Show
        when={created()}
        fallback={
          <>
            <Problem text={createError()} />
            <div class="sf-settings__grid sf-settings__grid--wide">
              <void-field label="Name">
                <void-input
                  size="sm"
                  name="api_key_name"
                  placeholder={DEFAULT_NAME}
                  maxlength={64}
                  value={name()}
                  ref={voidEvents('void-input', { 'void-input': (e) => setName(e.detail.value) })}
                />
                <void-field-helper>Optional, to tell your keys apart.</void-field-helper>
              </void-field>
              <void-field label="User">
                <void-input
                  size="sm"
                  name="api_key_principal"
                  value={principal() ?? props.currentUsername}
                  ref={voidEvents('void-input', { 'void-input': (e) => setPrincipal(e.detail.value) })}
                />
                <void-field-helper>Who the key signs in as. A new name makes a new agent.</void-field-helper>
              </void-field>
              <void-field label="Scopes">
                <void-input
                  size="sm"
                  name="api_key_scopes"
                  value={scopes()}
                  ref={voidEvents('void-input', { 'void-input': (e) => setScopes(e.detail.value) })}
                />
                <void-field-helper>Separated by commas. Only a super admin may give others than agent-build.</void-field-helper>
              </void-field>
              <void-field label="Expires after">
                <void-select
                  size="sm"
                  aria-label="Expires after"
                  value={expiry()}
                  ref={voidEvents('void-select', { 'void-change': (e) => setExpiry(e.detail.value) })}
                >
                  <select value={expiry()} disabled={creating()}>
                    <For each={EXPIRIES}>{(e) => <option value={e.value}>{e.label}</option>}</For>
                  </select>
                </void-select>
              </void-field>
            </div>
            <void-button
              class="sf-settings__choice"
              size="sm"
              variant="filled"
              disabled={creating() || undefined}
              ref={voidEvents('void-button', { 'void-click': () => void create() })}
            >
              {creating() ? 'Creating…' : 'Create API key'}
            </void-button>
          </>
        }
      >
        {(key) => <NewKey made={key()} onDone={() => setCreated(null)} />}
      </Show>

      <div class="sf-api-keys__filter">
        <void-segmented-control
          aria-label="Whose keys"
          value={everyone() ? 'all' : 'mine'}
          ref={voidEvents('void-segmented-control', {
            'void-change': (e) => {
              setStatus('');
              void showOf(e.detail.value === 'all');
            },
          })}
        >
          <void-segmented-control-item value="mine">Your keys</void-segmented-control-item>
          <void-segmented-control-item value="all">All keys</void-segmented-control-item>
        </void-segmented-control>
        <void-input
          size="sm"
          type="search"
          name="api_key_filter"
          aria-label="Search API keys"
          placeholder="Search names, users or scopes"
          value={query()}
          ref={voidEvents('void-input', {
            'void-input': (e) => {
              setQuery(e.detail.value);
              setLimit(KEYS_SHOWN);
            },
          })}
        />
      </div>
      <Problem text={loadError()} />
      <div class="sf-settings__desc sf-groups__status" role="status">
        {status()}
      </div>
      <Show when={!keys() && !loadError()}>
        <void-skeleton shape="text" />
      </Show>
      <Show when={keys() && found().length === 0}>
        <div class="sf-muted">{query().trim() ? 'No API keys match the search.' : 'No API keys yet.'}</div>
      </Show>
      <div class="sf-directory__list" role="list" aria-label="API keys">
        <For each={sorted().slice(0, limit())} keyed={(k) => k.id}>
          {(key) => (
            <div class="sf-directory__row" role="listitem" data-api-key={key().id}>
              <span class="sf-directory__text">
                <span class="sf-directory__name">{key().name}</span>
                <span class="sf-muted">
                  {key().principal === props.currentUsername ? 'You' : key().principal}
                  {key().scopes?.length ? ` · ${key().scopes!.join(', ')}` : ''}
                </span>
                <span class="sf-muted">
                  <code>{key().keyPrefix}…</code> · Created <When at={key().createdAt} />
                </span>
                <span class="sf-muted">
                  <Show when={key().lastUsedAt} fallback="Never used">
                    {(at) => <>Last used <When at={at()} /></>}
                  </Show>
                  {' · '}
                  <Show
                    when={key().revokedAt}
                    fallback={
                      <Show when={key().expiresAt} fallback="Never expires">
                        {(at) => <>{stateOf(key()) === 'Expired' ? 'Expired' : 'Expires'} <When at={at()} /></>}
                      </Show>
                    }
                  >
                    {(at) => <>Revoked <When at={at()} /></>}
                  </Show>
                </span>
              </span>
              <span class="sf-directory__actions">
                <void-badge
                  size="sm"
                  variant="outline"
                  color={BADGES[stateOf(key())]}
                >
                  {stateOf(key())}
                </void-badge>
                <Show when={stateOf(key()) === 'Active'}>
                  <void-button
                    size="sm"
                    variant="outline"
                    aria-label={`Revoke ${key().name} (${key().keyPrefix})`}
                    ref={voidEvents('void-button', { 'void-click': () => askRevoke(key()) })}
                  >
                    Revoke
                  </void-button>
                </Show>
              </span>
            </div>
          )}
        </For>
      </div>
      <ShowMore shown={limit()} total={sorted().length} what="keys" onMore={() => setLimit((n) => n + KEYS_SHOWN)} />
      <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
    </void-stack>
  );
}

function When(props: { at: string }) {
  return <time datetime={props.at}>{formatLocalizedTimestamp(props.at)}</time>;
}

/** The secret of a new key, the only time it can be seen. */
function NewKey(props: { made: CreatedApiKey; onDone: () => void }) {
  const [copied, setCopied] = createSignal(false);
  const [error, setError] = createSignal('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  let root: HTMLElement | undefined;
  // The button that had the focus is gone.
  onSettled(() => root?.querySelector<HTMLElement>('void-button')?.focus());
  onCleanup(() => clearTimeout(timer));

  async function copy() {
    try {
      await navigator.clipboard.writeText(props.made.key);
    } catch {
      setError("Couldn't copy the key. Select it and copy it yourself.");
      return;
    }
    setError('');
    setCopied(true);
    clearTimeout(timer);
    timer = setTimeout(() => setCopied(false), COPIED_MS);
  }

  return (
    <void-stack gap="inside" ref={(el: HTMLElement) => (root = el)}>
      <void-alert color="warning" role="status">
        <void-alert-title>{`Copy ${props.made.name} for ${props.made.principal} now`}</void-alert-title>
        <void-alert-description>
          This is the only time the key is shown. Once you leave this tab or press Done, nobody can see it again.
        </void-alert-description>
      </void-alert>
      <Problem text={error()} />
      <div class="sf-api-keys__secret">
        <void-input size="sm" name="api_key_secret" aria-label="New API key" readonly value={props.made.key} />
        <void-button size="sm" variant="filled" ref={voidEvents('void-button', { 'void-click': () => void copy() })}>
          {copied() ? 'Copied' : 'Copy key'}
        </void-button>
        <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onDone() })}>
          Done
        </void-button>
      </div>
    </void-stack>
  );
}
