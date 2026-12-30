// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import type { Handle, MentionGroup, User } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { bareName, changeFailure, groupNameProblem } from '../lib/mention-names';
import { domEvent, voidEvents } from '../lib/void-events';
import { IdentityBadge } from './identity-badge';
import { ConfirmDialog, Problem, ShowMore, type Confirmation } from './settings-parts';

const GROUPS_SHOWN = 50;
const PEOPLE_SHOWN = 10;

const byName = (a: string, b: string) => a.localeCompare(b);

interface GroupProps {
  group: MentionGroup;
  users: User[];
  /** The caller made the group: the server lets nobody else change it. */
  mine: boolean;
  onChanged: () => Promise<void>;
  onDelete: () => void;
}

/** The members of an open group, and who can be added once a name is typed. */
function Members(props: GroupProps) {
  const [query, setQuery] = createSignal('');
  const [limit, setLimit] = createSignal(PEOPLE_SHOWN);
  const [busy, setBusy] = createSignal('');
  const [error, setError] = createSignal('');
  const members = createMemo(() => new Set(props.group.members ?? []));
  const types = createMemo(() => new Map(props.users.map((u) => [u.username, u.type])));
  const people = createMemo(() => {
    const q = bareName(query()).toLowerCase();
    const inGroup = [...members()].sort(byName);
    if (!q) return inGroup;
    const others = props.mine ? props.users.map((u) => u.username).filter((name) => !members().has(name)) : [];
    const rank = (name: string) => (name.toLowerCase() === q ? 0 : name.toLowerCase().startsWith(q) ? 1 : 2);
    return [...inGroup, ...others]
      .filter((name) => name.toLowerCase().includes(q))
      .sort((a, b) => rank(a) - rank(b) || byName(a, b));
  });

  async function change(name: string) {
    if (busy()) return;
    const adding = !members().has(name);
    setBusy(name);
    setError('');
    try {
      if (adding) await getClient().addMentionGroupMember(props.group.slug, name);
      else await getClient().removeMentionGroupMember(props.group.slug, name);
      await props.onChanged();
    } catch (err) {
      setError(changeFailure(err, `@${name} could not be ${adding ? 'added' : 'removed'}.`));
    } finally {
      setBusy('');
    }
  }

  return (
    <div class="sf-groups__members">
      <Show when={props.mine || members().size > PEOPLE_SHOWN}>
        <void-input
          size="sm"
          type="search"
          name="group_people"
          aria-label={props.mine ? `Find people to add to or remove from @${props.group.slug}` : `Find members of @${props.group.slug}`}
          placeholder={props.mine ? 'Find people to add or remove' : 'Find members'}
          value={query()}
          ref={voidEvents('void-input', {
            'void-input': (e) => {
              setQuery(e.detail.value);
              setLimit(PEOPLE_SHOWN);
            },
          })}
        />
      </Show>
      <Problem text={error()} />
      <Show when={people().length === 0}>
        <div class="sf-muted">{query().trim() ? 'Nobody matches.' : 'No members yet.'}</div>
      </Show>
      <div class="sf-directory__list" role="list" aria-label={`People in @${props.group.slug}`}>
        <For each={people().slice(0, limit())}>
          {(name) => (
            <div class="sf-groups__person" role="listitem" data-person={name}>
              <span class="sf-directory__name">{name}</span>
              <IdentityBadge type={types().get(name)} />
              <Show when={query().trim() && members().has(name)}>
                <void-badge size="sm" variant="outline">Member</void-badge>
              </Show>
              <Show when={props.mine}>
                <void-button
                  size="sm"
                  variant={members().has(name) ? 'ghost' : 'outline'}
                  aria-label={members().has(name) ? `Remove ${name}` : `Add ${name}`}
                  disabled={busy() === name || undefined}
                  ref={voidEvents('void-button', { 'void-click': () => void change(name) })}
                >
                  {members().has(name) ? 'Remove' : 'Add'}
                </void-button>
              </Show>
            </div>
          )}
        </For>
      </div>
      <ShowMore
        shown={limit()}
        total={people().length}
        what="people"
        onMore={() => setLimit((n) => n + 5 * PEOPLE_SHOWN)}
      />
    </div>
  );
}

function GroupRow(props: GroupProps) {
  const [open, setOpen] = createSignal(false);
  const count = () => props.group.members?.length ?? 0;
  return (
    <div class="sf-directory__row" role="listitem" data-group={props.group.slug}>
      <span class="sf-directory__text">
        <span class="sf-directory__name">@{props.group.slug}</span>
        <Show when={props.group.createdBy}>
          <span class="sf-muted">{props.mine ? 'Managed by you' : `Managed by ${props.group.createdBy}`}</span>
        </Show>
      </span>
      <span class="sf-directory__actions">
        <void-badge size="sm" variant="outline">{count() === 1 ? '1 member' : `${count()} members`}</void-badge>
        <void-button
          size="sm"
          variant="outline"
          aria-label={`${open() ? 'Hide' : props.mine ? 'Edit' : 'Show'} members of @${props.group.slug}`}
          ref={voidEvents('void-button', { 'void-click': () => setOpen((o) => !o) })}
        >
          {open() ? 'Hide' : props.mine ? 'Edit' : 'Show'}
        </void-button>
        <Show when={props.mine}>
          <void-button
            size="sm"
            variant="outline"
            aria-label={`Delete @${props.group.slug}`}
            ref={voidEvents('void-button', { 'void-click': () => props.onDelete() })}
          >
            Delete
          </void-button>
        </Show>
      </span>
      <Show when={open()}>
        <Members {...props} />
      </Show>
    </div>
  );
}

interface MentionGroupsSettingsProps {
  users: User[];
  currentUsername: string;
  onChanged?: () => void;
}

/** The mention groups: names such as @design that mention all their members. */
export function MentionGroupsSettings(props: MentionGroupsSettingsProps) {
  const [groups, setGroups] = createSignal<MentionGroup[] | null>(null);
  const [handles, setHandles] = createSignal<Handle[]>([]);
  const [loadError, setLoadError] = createSignal('');
  const [query, setQuery] = createSignal('');
  const [limit, setLimit] = createSignal(GROUPS_SHOWN);
  const [name, setName] = createSignal('');
  const [creating, setCreating] = createSignal(false);
  const [createError, setCreateError] = createSignal('');
  const [status, setStatus] = createSignal('');
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  let gone = false;
  let loads = 0;
  async function load() {
    const mine = ++loads;
    try {
      const [list, names] = await Promise.all([
        getClient().listMentionGroups(),
        // Only to say early that a name is taken; the server checks it anyway.
        getClient().listHandles(true).catch(() => [] as Handle[]),
      ]);
      if (gone || mine !== loads) return;
      // Handles are kept as groups too, and have a tab of their own.
      setGroups(list.filter((g) => g.mode !== 'exclusive').sort((a, b) => byName(a.slug, b.slug)));
      setHandles(names);
      setLoadError('');
    } catch (err) {
      if (!gone && mine === loads) setLoadError(changeFailure(err, 'The groups could not be loaded.'));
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

  async function changed() {
    await load();
    props.onChanged?.();
  }

  const taken = createMemo(
    () => new Set([...props.users.map((u) => u.username), ...handles().map((h) => h.slug), ...(groups() ?? []).map((g) => g.slug)]),
  );
  const newName = () => bareName(name());
  const nameProblem = () => (creating() ? '' : groupNameProblem(newName(), taken()));
  const ready = () => newName() !== '' && !nameProblem() && !creating();
  const found = createMemo(() => {
    const q = bareName(query()).toLowerCase();
    return (groups() ?? []).filter((g) => g.slug.toLowerCase().includes(q));
  });

  async function create() {
    if (!ready()) return;
    const slug = newName();
    setCreating(true);
    setCreateError('');
    setStatus('');
    try {
      await getClient().createMentionGroup(slug);
      setName('');
      setQuery('');
      await changed();
      setStatus(`Created @${slug}. Open it with Edit to add members.`);
    } catch (err) {
      setCreateError(changeFailure(err, `@${slug} could not be created.`));
    } finally {
      setCreating(false);
    }
  }

  function askDelete(slug: string) {
    setAsked({
      title: `Delete @${slug}?`,
      text: `@${slug} no longer mentions anyone. Its members and the messages that mention it stay. This can't be undone.`,
      action: 'Delete group',
      run: async () => {
        setStatus('');
        try {
          await getClient().deleteMentionGroup(slug);
        } catch (err) {
          throw new Error(changeFailure(err, 'The group could not be deleted.'));
        }
        await changed();
        setStatus(`Deleted @${slug}.`);
      },
    });
  }

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">Mention groups</h4>
      <div class="sf-settings__desc">
        Mentioning a group mentions all its members. Only who made a group can change or delete it.
      </div>
      <div class="sf-groups__create">
        <void-field label="New group" error={nameProblem()}>
          <void-input
            size="sm"
            name="new_group"
            autocapitalize="off"
            value={name()}
            ref={[
              voidEvents('void-input', {
                'void-input': (e) => {
                  setName(e.detail.value);
                  setCreateError('');
                },
              }),
              domEvent('keydown', (e) => {
                if (e.key === 'Enter') void create();
              }),
            ]}
          />
          <void-field-helper>Letters, digits, _ and -. People write it after an @.</void-field-helper>
        </void-field>
        <void-button
          class="sf-settings__choice"
          size="sm"
          variant="filled"
          disabled={!ready() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void create() })}
        >
          {creating() ? 'Creating…' : 'Create group'}
        </void-button>
        <Problem text={createError()} />
        <div role="status" class="sf-groups__status">
          <Show when={status()}>
            <void-alert color="success">
              <void-alert-description>{status()}</void-alert-description>
            </void-alert>
          </Show>
        </div>
      </div>
      <void-input
        size="sm"
        type="search"
        name="group_filter"
        aria-label="Search groups"
        placeholder="Search groups"
        value={query()}
        ref={voidEvents('void-input', {
          'void-input': (e) => {
            setQuery(e.detail.value);
            setLimit(GROUPS_SHOWN);
          },
        })}
      />
      <Problem text={loadError()} />
      <Show when={!groups() && !loadError()}>
        <void-skeleton shape="text" />
      </Show>
      <Show when={groups() && found().length === 0}>
        <div class="sf-muted">{query().trim() ? 'No groups match the search.' : 'No groups yet.'}</div>
      </Show>
      <div class="sf-directory__list" role="list" aria-label="Mention groups">
        {/* Keyed by name, so that a group stays open when it is loaded again. */}
        <For each={found().slice(0, limit())} keyed={(g) => g.slug}>
          {(group) => (
            <GroupRow
              group={group()}
              users={props.users}
              mine={props.currentUsername !== '' && group().createdBy === props.currentUsername}
              onChanged={changed}
              onDelete={() => askDelete(group().slug)}
            />
          )}
        </For>
      </div>
      <ShowMore shown={limit()} total={found().length} what="groups" onMore={() => setLimit((n) => n + GROUPS_SHOWN)} />
      <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
    </void-stack>
  );
}
