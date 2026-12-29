// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import type { Handle } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { bareName, changeFailure } from '../lib/mention-names';
import { voidEvents } from '../lib/void-events';
import { ConfirmDialog, Problem, ShowMore, type Confirmation } from './settings-parts';

const HANDLES_SHOWN = 50;

interface RoleHandlesSettingsProps {
  currentUsername: string;
  /** The caller has manage_roles: they may release anyone's handle, and delete those nobody holds. */
  canManage: boolean;
}

/** The role handles: names such as @sharkfin that mention whoever holds them. */
export function RoleHandlesSettings(props: RoleHandlesSettingsProps) {
  const [handles, setHandles] = createSignal<Handle[] | null>(null);
  const [loadError, setLoadError] = createSignal('');
  const [query, setQuery] = createSignal('');
  const [limit, setLimit] = createSignal(HANDLES_SHOWN);
  const [busy, setBusy] = createSignal('');
  /** What went wrong, by handle. */
  const [errors, setErrors] = createSignal<Record<string, string>>({});
  /** Handles the server said the caller may not claim. Who may is in the policy, which only it knows. */
  const [refused, setRefused] = createSignal<ReadonlySet<string>>(new Set<string>());
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  let gone = false;
  let loads = 0;
  async function load() {
    const mine = ++loads;
    try {
      const list = await getClient().listHandles(true);
      if (gone || mine !== loads) return;
      setHandles(list.filter((h) => h.mode === 'exclusive').sort((a, b) => a.slug.localeCompare(b.slug)));
      setLoadError('');
    } catch (err) {
      if (!gone && mine === loads) setLoadError(changeFailure(err, 'The handles could not be loaded.'));
    }
  }
  const reload = () => void load();
  onSettled(() => {
    reload();
    getClient().on('handle.changed', reload);
    getClient().on('reconnect', reload);
  });
  onCleanup(() => {
    gone = true;
    getClient().off('handle.changed', reload);
    getClient().off('reconnect', reload);
  });

  const found = createMemo(() => {
    const q = bareName(query()).toLowerCase();
    return (handles() ?? []).filter((h) => h.slug.toLowerCase().includes(q) || h.holder?.toLowerCase().includes(q));
  });
  const isMine = (h: Handle) => props.currentUsername !== '' && h.holder === props.currentUsername;

  const claimFailure = (slug: string, err: unknown) => {
    const text = changeFailure(err, `@${slug} could not be claimed.`);
    if (/not allowed to claim/i.test(text)) setRefused((prev) => new Set(prev).add(slug));
    return text;
  };
  const claim = (slug: string) => getClient().claimHandle(slug);
  const release = (slug: string) => getClient().releaseHandle(slug);

  /** A change that is made at once, with its error in the handle's row. */
  async function change(slug: string, run: () => Promise<unknown>, failure: (err: unknown) => string) {
    if (busy()) return;
    setBusy(slug);
    setErrors((prev) => ({ ...prev, [slug]: '' }));
    try {
      await run();
      await load();
    } catch (err) {
      const text = failure(err);
      setErrors((prev) => ({ ...prev, [slug]: text }));
    } finally {
      setBusy('');
    }
  }

  /** A change that is asked about first, with its error in the question. */
  function ask(question: Omit<Confirmation, 'run'>, run: () => Promise<unknown>, failure: (err: unknown) => string) {
    setAsked({
      ...question,
      run: async () => {
        try {
          await run();
        } catch (err) {
          throw new Error(failure(err));
        }
        await load();
      },
    });
  }

  function onClaim({ slug, holder }: Handle) {
    if (!holder) return void change(slug, () => claim(slug), (err) => claimFailure(slug, err));
    ask(
      {
        title: `Take over @${slug}?`,
        text: `${holder} holds @${slug} now and loses it. From then on, mentions of @${slug} reach you.`,
        action: 'Take over',
      },
      () => claim(slug),
      (err) => claimFailure(slug, err),
    );
  }

  function onRelease(handle: Handle) {
    const { slug, holder } = handle;
    const failure = (err: unknown) => changeFailure(err, `@${slug} could not be released.`);
    if (isMine(handle)) return void change(slug, () => release(slug), failure);
    ask(
      {
        title: `Release @${slug}?`,
        text: `${holder} holds @${slug} now and loses it. Mentions of @${slug} reach nobody until someone claims it.`,
        action: 'Release',
      },
      () => release(slug),
      failure,
    );
  }

  function onDelete({ slug }: Handle) {
    ask(
      {
        title: `Delete @${slug}?`,
        text: `@${slug} is removed from the list and from mention suggestions. Claiming the name again makes a new handle.`,
        action: 'Delete handle',
      },
      () => getClient().deleteHandle(slug),
      (err) => changeFailure(err, `@${slug} could not be deleted.`),
    );
  }

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">Role handles</h4>
      <div class="sf-settings__desc">
        Mentioning a handle mentions whoever holds it, one at a time. The server's policy and teams decide who may claim which.
      </div>
      <void-input
        size="sm"
        type="search"
        name="handle_filter"
        aria-label="Search handles"
        placeholder="Search handles or holders"
        value={query()}
        ref={voidEvents('void-input', {
          'void-input': (e) => {
            setQuery(e.detail.value);
            setLimit(HANDLES_SHOWN);
          },
        })}
      />
      <Problem text={loadError()} />
      <Show when={!handles() && !loadError()}>
        <void-skeleton shape="text" />
      </Show>
      <Show when={handles() && found().length === 0}>
        <div class="sf-muted">{query().trim() ? 'No handles match the search.' : 'No handles yet.'}</div>
      </Show>
      <div class="sf-directory__list" role="list" aria-label="Role handles">
        <For each={found().slice(0, limit())} keyed={(h) => h.slug}>
          {(handle) => {
            const slug = () => handle().slug;
            const pending = () => busy() === slug() || undefined;
            return (
              <div class="sf-directory__row" role="listitem" data-handle={slug()}>
                <span class="sf-directory__text">
                  <span class="sf-directory__name">@{slug()}</span>
                  <span class="sf-muted">
                    {handle().holder ? `Held by ${isMine(handle()) ? 'you' : handle().holder}` : 'Nobody holds it'}
                  </span>
                </span>
                <span class="sf-directory__actions">
                  <Show
                    when={handle().holder}
                    fallback={<void-badge size="sm" color="warning">Unheld</void-badge>}
                  >
                    <void-badge size="sm" variant="outline" color={handle().holderOnline ? 'success' : undefined}>
                      {handle().holderOnline ? 'Online' : 'Offline'}
                    </void-badge>
                  </Show>
                  <Show when={!isMine(handle()) && !refused().has(slug())}>
                    <void-button
                      size="sm"
                      variant="outline"
                      aria-label={`Claim @${slug()}`}
                      disabled={pending()}
                      ref={voidEvents('void-button', { 'void-click': () => onClaim(handle()) })}
                    >
                      Claim
                    </void-button>
                  </Show>
                  <Show when={handle().holder && (isMine(handle()) || props.canManage)}>
                    <void-button
                      size="sm"
                      variant="outline"
                      aria-label={`Release @${slug()}`}
                      disabled={pending()}
                      ref={voidEvents('void-button', { 'void-click': () => onRelease(handle()) })}
                    >
                      Release
                    </void-button>
                  </Show>
                  <Show when={!handle().holder && props.canManage}>
                    <void-button
                      size="sm"
                      variant="outline"
                      aria-label={`Delete @${slug()}`}
                      disabled={pending()}
                      ref={voidEvents('void-button', { 'void-click': () => onDelete(handle()) })}
                    >
                      Delete
                    </void-button>
                  </Show>
                </span>
                <Show when={errors()[slug()]}>
                  <div class="sf-directory__problem">
                    <Problem text={errors()[slug()]!} />
                  </div>
                </Show>
              </div>
            );
          }}
        </For>
      </div>
      <ShowMore shown={limit()} total={found().length} what="handles" onMore={() => setLimit((n) => n + HANDLES_SHOWN)} />
      <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
    </void-stack>
  );
}
