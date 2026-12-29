// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import type { PolicyRevision } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { formatLocalizedTimestamp } from '../lib/date';
import { voidEvents } from '../lib/void-events';
import { CodeBlock } from './code-block';
import { Problem } from './settings-parts';

const PAGE = 20;
const FAILED = 'Could not load policy revisions.';

/** The policy as it was saved, except that one without any line breaks is laid out to be read. */
function readable(text: string): string {
  if (text.trim().includes('\n')) return text;
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

/** The saved versions of the policy, to look at. Needs manage_roles. */
export function PolicyRevisions(props: {
  /** Counts the loads of the policy: the list is loaded again after each of them. */
  policyLoads: number;
}) {
  const [revisions, setRevisions] = createSignal<PolicyRevision[] | null>(null);
  const [nextBefore, setNextBefore] = createSignal<number | undefined>(undefined);
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal('');

  let latest = 0;
  onCleanup(() => {
    latest = -1;
  });

  async function load(before?: number) {
    const mine = ++latest;
    setLoading(true);
    setError('');
    try {
      const page = await getClient().listPolicyRevisions({ before, limit: PAGE });
      if (mine !== latest) return;
      setRevisions((shown) => (before === undefined ? page.revisions : [...(shown ?? []), ...page.revisions]));
      setNextBefore(page.nextBefore);
    } catch {
      if (mine === latest) setError(FAILED);
    } finally {
      if (mine === latest) setLoading(false);
    }
  }
  createEffect(
    () => props.policyLoads,
    () => void load(),
  );

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">Revision history</h4>
      <div class="sf-settings__desc">View earlier saved versions of this policy.</div>
      <Problem text={error()} />
      <Show when={loading() && !revisions()}>
        <div class="sf-muted" role="status">Loading revisions…</div>
      </Show>
      <Show when={revisions()?.length === 0}>
        <div class="sf-muted">No saved revisions yet.</div>
      </Show>
      <div class="sf-directory__list" role="list" aria-label="Revision history">
        <For each={revisions() ?? []} keyed={(r) => r.revision}>
          {(revision) => <Revision revision={revision()} />}
        </For>
      </div>
      <Show when={nextBefore() !== undefined}>
        <void-button
          class="sf-settings__choice"
          size="sm"
          variant="ghost"
          disabled={loading() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void load(nextBefore()) })}
        >
          Show more
        </void-button>
      </Show>
    </void-stack>
  );
}

function Revision(props: { revision: PolicyRevision }) {
  const [open, setOpen] = createSignal(false);
  const [text, setText] = createSignal<string | null>(null);
  const [error, setError] = createSignal('');
  let loading = false;

  // A revision never changes, so its text is read once.
  async function show() {
    setOpen(true);
    if (loading || text() !== null) return;
    loading = true;
    setError('');
    try {
      setText(readable(await getClient().policyRevisionText(props.revision.revision)));
    } catch {
      setError(FAILED);
    } finally {
      loading = false;
    }
  }
  const action = () => (open() ? 'Hide policy' : 'Show policy');

  return (
    <div class="sf-directory__row" role="listitem" data-policy-revision={props.revision.revision}>
      <span class="sf-directory__text">
        <span>
          <span class="sf-directory__name">{`Revision ${props.revision.revision}`}</span>
          <span class="sf-muted">
            <Show when={props.revision.createdBy}>{` · ${props.revision.createdBy}`}</Show>
            {' · '}
            <time datetime={props.revision.createdAt}>{formatLocalizedTimestamp(props.revision.createdAt)}</time>
          </span>
        </span>
        <Show when={props.revision.note}>
          <span class="sf-muted">{props.revision.note}</span>
        </Show>
      </span>
      <void-collapsible
        class="sf-policy-revision"
        open={open() || undefined}
        ref={voidEvents('void-collapsible', { 'void-open': () => void show(), 'void-close': () => setOpen(false) })}
      >
        <void-collapsible-trigger aria-label={`${action()}: Revision ${props.revision.revision}`}>{action()}</void-collapsible-trigger>
        <void-collapsible-content>
          <Problem text={error()} />
          <Show when={text() !== null}>
            <CodeBlock code={text()!} language="json" maxHeight="20rem" />
          </Show>
        </void-collapsible-content>
      </void-collapsible>
    </div>
  );
}
