// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel } from '@workfort/sharkfin-client';
import { getApiBaseUrl, getClient } from '../client';

export type NotifyLevel = 'all' | 'mentions' | 'none';

export interface AutoJoinEntry {
  channel: string;
  level: NotifyLevel;
}

interface PolicyResponse {
  source: 'file' | 'db' | 'none';
  path?: string;
  version: number;
  policy_raw: string;
  updated_by?: string;
  note?: string;
}

interface AdminRoleInfo {
  name: string;
  built_in: boolean;
  permissions: string[];
}

const VALID_LEVELS = new Set<string>(['all', 'mentions', 'none']);

/** Parses server auto_join_channels string into structured entries. Defaults to general:all when unset. */
export function parseAutoJoinSetting(raw: string | undefined): AutoJoinEntry[] {
  if (raw === undefined) {
    return [{ channel: 'general', level: 'all' }];
  }
  const trimmed = raw.trim();
  if (trimmed === '') return [];

  const seen = new Set<string>();
  const out: AutoJoinEntry[] = [];
  for (const part of trimmed.split(',')) {
    const entry = part.trim();
    if (!entry) continue;
    const colonIdx = entry.indexOf(':');
    const channel = (colonIdx >= 0 ? entry.slice(0, colonIdx) : entry).trim().replace(/^#/, '');
    if (!channel || seen.has(channel)) continue;
    const rawLevel = colonIdx >= 0 ? entry.slice(colonIdx + 1).trim().toLowerCase() : 'all';
    const level: NotifyLevel = VALID_LEVELS.has(rawLevel) ? (rawLevel as NotifyLevel) : 'all';
    seen.add(channel);
    out.push({ channel, level });
  }
  return out;
}

/** Serializes structured auto-join entries into canonical "ch1:level1,ch2:level2" form. */
export function serializeAutoJoinSetting(entries: AutoJoinEntry[]): string {
  return entries.map((e) => `${e.channel}:${e.level}`).join(',');
}

interface SettingsDialogProps {
  open: boolean;
  channels: Channel[];
  onClose: () => void;
}

export function SettingsDialog(props: SettingsDialogProps) {
  const [activeTab, setActiveTab] = createSignal('general');
  const [entries, setEntries] = createSignal<AutoJoinEntry[]>([]);
  const [loading, setLoading] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [newChannel, setNewChannel] = createSignal('');
  const [newLevel, setNewLevel] = createSignal<NotifyLevel>('all');

  // Dynamic runtime overrides (persisted in DB settings; empty falls back to startup flag).
  const [sessionTTL, setSessionTTL] = createSignal('');
  const [initialSessionTTL, setInitialSessionTTL] = createSignal('');
  const [presenceTimeout, setPresenceTimeout] = createSignal('');
  const [initialPresenceTimeout, setInitialPresenceTimeout] = createSignal('');
  const [alertChannel, setAlertChannel] = createSignal('');
  const [initialAlertChannel, setInitialAlertChannel] = createSignal('');

  // Policy tab state.
  const [policyLoading, setPolicyLoading] = createSignal(false);
  const [policyBusy, setPolicyBusy] = createSignal(false);
  const [policySource, setPolicySource] = createSignal<'file' | 'db' | 'none'>('none');
  const [policyPath, setPolicyPath] = createSignal('');
  const [policyVersion, setPolicyVersion] = createSignal(0);
  const [policyRaw, setPolicyRaw] = createSignal('');
  const [policyNote, setPolicyNote] = createSignal('');
  const [policyError, setPolicyError] = createSignal('');
  const [policyStatus, setPolicyStatus] = createSignal('');

  // Roles tab state.
  const [rolesLoading, setRolesLoading] = createSignal(false);
  const [rolesError, setRolesError] = createSignal('');
  const [roles, setRoles] = createSignal<AdminRoleInfo[]>([]);

  const availableChannels = createMemo(() => {
    const selected = new Set(entries().map((e) => e.channel));
    return props.channels.filter((c) => c.public && !selected.has(c.name));
  });

  createEffect(() => {
    const avail = availableChannels();
    if (avail.length === 0) {
      setNewChannel('');
    } else if (!avail.some((c) => c.name === newChannel())) {
      setNewChannel(avail[0].name);
    }
  });

  async function loadPolicyState() {
    if (typeof fetch !== 'function') return;
    setPolicyLoading(true);
    setPolicyError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/admin/policy`, {
        credentials: 'same-origin',
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      const data = (await res.json()) as PolicyResponse;
      setPolicySource(data.source);
      setPolicyPath(data.path ?? '');
      setPolicyVersion(data.version ?? 0);
      setPolicyRaw(data.policy_raw ?? '');
      setPolicyNote(data.note ?? '');
    } catch (err) {
      setPolicyError(err instanceof Error ? err.message : 'Failed to load policy.');
    } finally {
      setPolicyLoading(false);
    }
  }

  async function loadRolesState() {
    if (typeof fetch !== 'function') return;
    setRolesLoading(true);
    setRolesError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/admin/roles`, {
        credentials: 'same-origin',
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      const data = (await res.json()) as { roles?: AdminRoleInfo[] };
      setRoles(Array.isArray(data.roles) ? data.roles : []);
    } catch (err) {
      setRolesError(err instanceof Error ? err.message : 'Failed to load roles.');
    } finally {
      setRolesLoading(false);
    }
  }

  createEffect(() => {
    if (!props.open) return;
    setError('');
    setPolicyStatus('');
    setPolicyError('');
    setLoading(true);
    setNewLevel('all');
    getClient()
      .getSettings()
      .then((settings) => {
        setEntries(parseAutoJoinSetting(settings['auto_join_channels']));
        const ttl = settings['session_ttl'] ?? '';
        const pt = settings['presence_timeout'] ?? '';
        const am = settings['alertmanager_channel'] ?? '';
        setSessionTTL(ttl);
        setInitialSessionTTL(ttl);
        setPresenceTimeout(pt);
        setInitialPresenceTimeout(pt);
        setAlertChannel(am);
        setInitialAlertChannel(am);
      })
      .catch(() => {
        setError('Failed to load server settings.');
      })
      .finally(() => setLoading(false));

    void loadPolicyState();
    void loadRolesState();
  });

  function updateLevel(channel: string, level: NotifyLevel) {
    setEntries((prev) => prev.map((e) => (e.channel === channel ? { ...e, level } : e)));
  }

  function removeChannel(channel: string) {
    setEntries((prev) => prev.filter((e) => e.channel !== channel));
  }

  function addChannel() {
    const ch = newChannel().trim();
    if (!ch || entries().some((e) => e.channel === ch)) return;
    setEntries((prev) => [...prev, { channel: ch, level: newLevel() }]);
    setNewLevel('all');
  }

  async function handleSave() {
    if (saving()) return;
    setSaving(true);
    setError('');
    try {
      const client = getClient();
      await client.setSetting('auto_join_channels', serializeAutoJoinSetting(entries()));
      if (sessionTTL().trim() !== initialSessionTTL().trim()) {
        await client.setSetting('session_ttl', sessionTTL().trim());
        setInitialSessionTTL(sessionTTL().trim());
      }
      if (presenceTimeout().trim() !== initialPresenceTimeout().trim()) {
        await client.setSetting('presence_timeout', presenceTimeout().trim());
        setInitialPresenceTimeout(presenceTimeout().trim());
      }
      if (alertChannel().trim() !== initialAlertChannel().trim()) {
        await client.setSetting('alertmanager_channel', alertChannel().trim());
        setInitialAlertChannel(alertChannel().trim());
      }
      props.onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save server settings.');
    } finally {
      setSaving(false);
    }
  }

  async function handleValidatePolicy() {
    if (policyBusy() || typeof fetch !== 'function') return;
    setPolicyBusy(true);
    setPolicyError('');
    setPolicyStatus('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/admin/policy/validate`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ policy: policyRaw() }),
      });
      const data = (await res.json()) as { valid?: boolean; error?: string };
      if (!res.ok || !data.valid) {
        throw new Error(data.error || `Validation failed (HTTP ${res.status})`);
      }
      setPolicyStatus('Policy syntax and structure are valid.');
    } catch (err) {
      setPolicyError(err instanceof Error ? err.message : 'Policy validation failed.');
    } finally {
      setPolicyBusy(false);
    }
  }

  async function handleImportPolicy() {
    if (policyBusy() || typeof fetch !== 'function') return;
    setPolicyBusy(true);
    setPolicyError('');
    setPolicyStatus('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/admin/policy/import`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ note: policyNote().trim() || undefined }),
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `Import failed (HTTP ${res.status})`);
      }
      const data = (await res.json()) as { version?: number; active_in_memory?: boolean };
      if (data.active_in_memory) {
        setPolicyStatus(`Imported policy revision v${data.version ?? '?'} and activated in memory.`);
      } else {
        setPolicyStatus(
          `Imported policy revision v${data.version ?? '?'} into DB. Omit --policy-file on restart to enable live DB policy edits.`,
        );
      }
      await loadPolicyState();
    } catch (err) {
      setPolicyError(err instanceof Error ? err.message : 'Failed to import policy.');
    } finally {
      setPolicyBusy(false);
    }
  }

  async function handleSavePolicy() {
    if (policyBusy() || policySource() === 'file' || typeof fetch !== 'function') return;
    setPolicyBusy(true);
    setPolicyError('');
    setPolicyStatus('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/admin/policy`, {
        method: 'PUT',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ policy: policyRaw(), note: policyNote().trim() }),
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `Save failed (HTTP ${res.status})`);
      }
      const data = (await res.json()) as { version?: number };
      setPolicyStatus(`Saved and activated policy revision v${data.version ?? '?'}.`);
      await loadPolicyState();
    } catch (err) {
      setPolicyError(err instanceof Error ? err.message : 'Failed to save policy.');
    } finally {
      setPolicyBusy(false);
    }
  }

  const policySourceLabel = () => {
    if (policySource() === 'db') return `DB-managed (v${policyVersion()})`;
    if (policySource() === 'file') return 'File-backed (read-only)';
    return 'None (RBAC fallback)';
  };

  return (
    <void-dialog size="lg" open={props.open || undefined} on:void-close={props.onClose}>
      <void-dialog-title>Server Settings</void-dialog-title>
      <void-dialog-body>
        <void-tabs
          value={activeTab()}
          on:void-change={(e: CustomEvent<{ value: string }>) => setActiveTab(e.detail.value)}
        >
          <void-tabs-list>
            <void-tabs-trigger value="general">Settings</void-tabs-trigger>
            <void-tabs-trigger value="policy">Policy</void-tabs-trigger>
            <void-tabs-trigger value="roles">Roles</void-tabs-trigger>
          </void-tabs-list>

          <void-tabs-content value="general">
            <void-stack gap="inside">
              <Show when={error()}>
                <void-alert color="error">
                  <void-alert-description>{error()}</void-alert-description>
                </void-alert>
              </Show>

              <Show when={loading()}>
                <void-stack gap="tight">
                  <void-skeleton shape="text" />
                  <void-skeleton shape="text" />
                </void-stack>
              </Show>

              <Show when={!loading()}>
                <h4 class="sf-settings__section-title">Auto-Join Public Channels</h4>
                <div class="sf-settings__desc">
                  Public channels automatically joined (and their initial watch level) when a new user or agent connects.
                </div>

                <Show
                  when={entries().length > 0}
                  fallback={<div class="sf-muted">No auto-join channels configured.</div>}
                >
                  <void-stack gap="tight">
                    <For each={entries()}>
                      {(entry) => (
                        <div class="sf-settings__row">
                          <span class="sf-settings__channel">#{entry.channel}</span>
                          <void-select
                            size="sm"
                            aria-label={`Notification level for #${entry.channel}`}
                            value={entry.level}
                            on:void-change={(e: CustomEvent<{ value: string }>) => {
                              const v = e.detail.value as NotifyLevel;
                              if (VALID_LEVELS.has(v)) updateLevel(entry.channel, v);
                            }}
                          >
                            <select value={entry.level}>
                              <option value="all">All messages</option>
                              <option value="mentions">Mentions only</option>
                              <option value="none">Muted (none)</option>
                            </select>
                          </void-select>
                          <void-button
                            size="sm"
                            variant="ghost"
                            aria-label={`Remove #${entry.channel}`}
                            on:void-click={() => removeChannel(entry.channel)}
                          >
                            Remove
                          </void-button>
                        </div>
                      )}
                    </For>
                  </void-stack>
                </Show>

                <Show when={availableChannels().length > 0}>
                  <div class="sf-settings__add">
                    <void-select
                      size="sm"
                      aria-label="Channel to add"
                      value={newChannel()}
                      on:void-change={(e: CustomEvent<{ value: string }>) => setNewChannel(e.detail.value)}
                    >
                      <select value={newChannel()}>
                        <For each={availableChannels()}>
                          {(ch) => <option value={ch.name}>#{ch.name}</option>}
                        </For>
                      </select>
                    </void-select>
                    <void-select
                      size="sm"
                      aria-label="Initial watch level"
                      value={newLevel()}
                      on:void-change={(e: CustomEvent<{ value: string }>) => {
                        const v = e.detail.value as NotifyLevel;
                        if (VALID_LEVELS.has(v)) setNewLevel(v);
                      }}
                    >
                      <select value={newLevel()}>
                        <option value="all">All messages</option>
                        <option value="mentions">Mentions only</option>
                        <option value="none">Muted (none)</option>
                      </select>
                    </void-select>
                    <void-button size="sm" variant="outline" on:void-click={addChannel}>
                      Add
                    </void-button>
                  </div>
                </Show>

                <h4 class="sf-settings__section-title">Runtime Overrides</h4>
                <div class="sf-settings__desc">
                  Override daemon startup flags live in the database. Leave a field empty to fall back to the server startup flag.
                </div>

                <div class="sf-settings__grid">
                  <void-field label="Session TTL" helper="Duration &ge; 1m (e.g. 168h)">
                    <void-input
                      size="sm"
                      name="session_ttl"
                      placeholder="168h (server default)"
                      value={sessionTTL()}
                      on:void-input={(e: CustomEvent<{ value: string }>) => setSessionTTL(e.detail.value)}
                    />
                  </void-field>

                  <void-field label="Presence Timeout" helper="Duration &ge; 5s (e.g. 20s)">
                    <void-input
                      size="sm"
                      name="presence_timeout"
                      placeholder="20s (server default)"
                      value={presenceTimeout()}
                      on:void-input={(e: CustomEvent<{ value: string }>) => setPresenceTimeout(e.detail.value)}
                    />
                  </void-field>

                  <void-field label="Alertmanager Channel" helper="Target channel for webhook alerts">
                    <void-input
                      size="sm"
                      name="alertmanager_channel"
                      placeholder="alerts (server default)"
                      value={alertChannel()}
                      on:void-input={(e: CustomEvent<{ value: string }>) => setAlertChannel(e.detail.value)}
                    />
                  </void-field>
                </div>
              </Show>
            </void-stack>
          </void-tabs-content>

          <void-tabs-content value="policy">
            <void-stack gap="inside">
              <div class="sf-policy__meta">
                <void-badge
                  size="sm"
                  color={policySource() === 'db' ? 'success' : policySource() === 'file' ? 'info' : 'default'}
                >
                  {policySourceLabel()}
                </void-badge>
                <Show when={policyPath()}>
                  <span class="sf-policy__path">{policyPath()}</span>
                </Show>
              </div>

              <Show when={policySource() === 'file'}>
                <void-alert color="info">
                  <void-alert-description>
                    Server started with --policy-file. Live edits are locked until you import into DB and restart without --policy-file.
                  </void-alert-description>
                </void-alert>
              </Show>

              <Show when={policyError()}>
                <void-alert color="error">
                  <void-alert-description>{policyError()}</void-alert-description>
                </void-alert>
              </Show>

              <Show when={policyStatus()}>
                <void-alert color="success">
                  <void-alert-description>{policyStatus()}</void-alert-description>
                </void-alert>
              </Show>

              <Show when={policyLoading()}>
                <void-skeleton shape="text" />
              </Show>

              <void-field label="Permissions Policy (HuJSON)">
                <void-textarea
                  class="sf-policy__editor"
                  name="policy_raw"
                  rows={12}
                  spellcheck="false"
                  value={policyRaw()}
                  readonly={policySource() === 'file' || undefined}
                  on:void-input={(e: CustomEvent<{ value: string }>) => setPolicyRaw(e.detail.value)}
                />
              </void-field>

              <void-field label="Revision Note" helper="Optional change note stored with DB policy revisions">
                <void-input
                  size="sm"
                  name="policy_note"
                  placeholder="Describe policy change"
                  value={policyNote()}
                  on:void-input={(e: CustomEvent<{ value: string }>) => setPolicyNote(e.detail.value)}
                />
              </void-field>

              <void-actions>
                <void-button
                  size="sm"
                  variant="outline"
                  disabled={policyBusy() || !policyRaw().trim() || undefined}
                  on:void-click={() => void handleValidatePolicy()}
                >
                  Validate
                </void-button>
                <Show when={policySource() === 'file'}>
                  <void-button
                    size="sm"
                    variant="filled"
                    disabled={policyBusy() || undefined}
                    on:void-click={() => void handleImportPolicy()}
                  >
                    Import file to DB
                  </void-button>
                </Show>
                <Show when={policySource() !== 'file'}>
                  <void-button
                    size="sm"
                    variant="filled"
                    disabled={policyBusy() || !policyRaw().trim() || undefined}
                    on:void-click={() => void handleSavePolicy()}
                  >
                    Save Policy
                  </void-button>
                </Show>
              </void-actions>
            </void-stack>
          </void-tabs-content>

          <void-tabs-content value="roles">
            <void-stack gap="inside">
              <div class="sf-settings__desc">
                Built-in and custom RBAC roles. super_admin is protected from deletion, demotion, and non-super_admin mutation.
              </div>

              <Show when={rolesError()}>
                <void-alert color="error">
                  <void-alert-description>{rolesError()}</void-alert-description>
                </void-alert>
              </Show>

              <Show when={rolesLoading()}>
                <void-skeleton shape="text" />
              </Show>

              <Show when={!rolesLoading() && roles().length === 0 && !rolesError()}>
                <div class="sf-muted">No roles returned.</div>
              </Show>

              <void-stack gap="tight">
                <For each={roles()}>
                  {(role) => (
                    <div class="sf-roles__item">
                      <div class="sf-roles__head">
                        <span class="sf-roles__name">{role.name}</span>
                        <Show when={role.name === 'super_admin'}>
                          <void-badge size="sm" color="warning">Protected</void-badge>
                        </Show>
                        <Show when={role.built_in}>
                          <void-badge size="sm" variant="outline">Built-in</void-badge>
                        </Show>
                      </div>
                      <div class="sf-roles__perms">
                        <For each={role.permissions}>
                          {(perm) => (
                            <void-badge size="sm" variant="outline">{perm}</void-badge>
                          )}
                        </For>
                      </div>
                    </div>
                  )}
                </For>
              </void-stack>
            </void-stack>
          </void-tabs-content>
        </void-tabs>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" on:void-click={props.onClose}>Cancel</void-button>
        <void-button
          variant="filled"
          disabled={loading() || saving() || activeTab() !== 'general' || undefined}
          on:void-click={() => void handleSave()}
        >
          {saving() ? 'Saving…' : 'Save'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
