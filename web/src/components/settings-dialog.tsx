// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel, User } from '@workfort/sharkfin-client';
import { getApiBaseUrl, getClient } from '../client';
import { identityTypeLabel } from '../lib/identity-type';
import { IMAGE_SIZES, imageSize, parseImageSize, setImageSize } from '../lib/image-size';
import { setShowLinkPreviews, showLinkPreviews } from '../lib/show-link-previews';
import { liveSearch, setLiveSearch } from '../lib/live-search';
import type { CustomMediaStore } from '../stores/custom-media';
import { isFortAdmin } from '../lib/auto-away';
import { ApiKeysSettings } from './api-keys-settings';
import { AutoAwayPolicyRows, MarkMeAwayRow } from './auto-away-settings';
import { ChannelNotifySettings } from './channel-notify-settings';
import { CloseIcon } from './close-icon';
import { CustomMediaSettings } from './custom-media-settings';
import { IdentityBadge } from './identity-badge';
import { MentionGroupsSettings } from './mention-groups-settings';
import { PolicyActivation } from './policy-activation';
import { PolicyRevisions } from './policy-revisions';
import { RoleHandlesSettings } from './role-handles-settings';
import { ConfirmDialog, type Confirmation } from './settings-parts';
import { SetupGrantsSettings } from './setup-grants-settings';
import { WebhooksSettings } from './webhooks-settings';
import { changeFailure } from '../lib/mention-names';
import { voidEvents } from '../lib/void-events';
import type { NotifyChange } from '../stores/channels';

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

interface AdminIdentityInfo {
  id: string;
  username: string;
  display_name?: string;
  type: string;
  role: string;
  deactivated: boolean;
  deactivated_at?: string;
}

/** The tabs everyone has; the others are for administrators, and Emojis for who manages those. */
const EVERYONES_TABS = new Set<string>(['preferences', 'notifications', 'groups', 'handles', 'webhooks']);
/** The tabs where each change is saved at once. */
const SAVED_AT_ONCE = new Set<string>([...EVERYONES_TABS, 'emojis', 'keys', 'setup-grants']);

const VALID_LEVELS = new Set<string>(['all', 'mentions', 'none']);

/** Per-surface notification mode (server: /api/v1/me/notification-preferences). */
export type NotificationMode = 'all' | 'starred_mentions' | 'mentions' | 'none';

export interface NotificationPreferences {
  desktop_mode: NotificationMode;
  mobile_mode: NotificationMode;
  /** Notify level of the channels the user joins from now on. */
  default_channel_notify_level: NotifyLevel;
}

export const NOTIFICATION_MODES: ReadonlyArray<{ value: NotificationMode; label: string }> = [
  { value: 'all', label: 'All messages' },
  { value: 'starred_mentions', label: 'Starred channels, DMs & @mentions' },
  { value: 'mentions', label: 'DMs & @mentions only' },
  { value: 'none', label: 'Nothing (paused)' },
];

const DEFAULT_CHANNEL_LEVELS: ReadonlyArray<{ value: NotifyLevel; label: string }> = [
  { value: 'mentions', label: 'Mentions only' },
  { value: 'all', label: 'All messages' },
  { value: 'none', label: 'Muted' },
];

/** The selects of the Notifications tab, each saved on its own. */
const NOTIFICATION_FIELDS: ReadonlyArray<{
  key: keyof NotificationPreferences;
  label: string;
  helper: string;
  options: ReadonlyArray<{ value: string; label: string }>;
}> = [
  { key: 'desktop_mode', label: 'Desktop notifications', helper: 'Browser and desktop app.', options: NOTIFICATION_MODES },
  { key: 'mobile_mode', label: 'Mobile notifications', helper: 'Phone and tablet app.', options: NOTIFICATION_MODES },
  {
    key: 'default_channel_notify_level',
    label: 'Default for new channels',
    helper: 'Applied when you join a new channel. Existing channels are not changed.',
    options: DEFAULT_CHANNEL_LEVELS,
  },
];

const DEFAULT_NOTIFICATION_PREFERENCES: NotificationPreferences = {
  desktop_mode: 'all',
  mobile_mode: 'starred_mentions',
  default_channel_notify_level: 'mentions',
};

function isNotificationMode(v: unknown): v is NotificationMode {
  return NOTIFICATION_MODES.some((m) => m.value === v);
}

function isNotifyLevel(v: unknown): v is NotifyLevel {
  return DEFAULT_CHANNEL_LEVELS.some((l) => l.value === v);
}

function parseNotificationPreferences(raw: unknown): NotificationPreferences {
  const r = (raw ?? {}) as Partial<Record<keyof NotificationPreferences, unknown>>;
  return {
    desktop_mode: isNotificationMode(r.desktop_mode) ? r.desktop_mode : DEFAULT_NOTIFICATION_PREFERENCES.desktop_mode,
    mobile_mode: isNotificationMode(r.mobile_mode) ? r.mobile_mode : DEFAULT_NOTIFICATION_PREFERENCES.mobile_mode,
    default_channel_notify_level: isNotifyLevel(r.default_channel_notify_level)
      ? r.default_channel_notify_level
      : DEFAULT_NOTIFICATION_PREFERENCES.default_channel_notify_level,
  };
}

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
  /** Shows the server's settings too. Without it there are only the caller's own preferences. */
  canAdminister?: boolean;
  /** The custom emojis and stickers, with a tab for those who may upload some. */
  customMedia?: CustomMediaStore;
  /** The caller may change the server's settings, the limits for uploads among them. */
  canSetLimits?: boolean;
  channels: Channel[];
  /** Who can be added to a mention group. */
  users?: User[];
  /** The signed-in user, who may change the groups they made and release the handles they hold. */
  currentUsername?: string;
  /** A mention group was created, changed or deleted. */
  onGroupsChanged?: () => void;
  onViewArchivedChannel?: (channel: Channel) => void;
  /** Saves a change of one channel's notification settings. Without it there is no list of channels. */
  onChannelNotify?: (channel: Channel, change: NotifyChange) => Promise<void>;
  onUsersChanged?: () => void;
  onChannelsChanged?: () => void;
  /** The address of public links was saved. */
  onShareAddressSaved?: () => void;
  onClose: () => void;
}

export function SettingsDialog(props: SettingsDialogProps) {
  const [chosenTab, setActiveTab] = createSignal('preferences');
  const canAdminister = createMemo(() => Boolean(props.canAdminister));
  const managedMedia = createMemo(() => (props.customMedia?.canUpload() ? props.customMedia : undefined));
  /** The server let the caller read the setup grant rules: a delegated administrator may not. */
  const [policyAdmin, setPolicyAdmin] = createSignal(false);
  /** The caller may change the auto-away policy, for which an administrator needs no other right. */
  const [fortAdmin, setFortAdmin] = createSignal(false);
  const activeTab = () => {
    const tab = chosenTab();
    const allowed =
      tab === 'emojis'
        ? Boolean(managedMedia())
        : tab === 'setup-grants'
          ? canAdminister() && policyAdmin()
          : tab === 'general'
            ? canAdminister() || fortAdmin()
            : canAdminister() || EVERYONES_TABS.has(tab);
    return allowed ? tab : 'preferences';
  };
  // The list of channels can be long: it is drawn once its tab was opened.
  const [notificationsOpened, setNotificationsOpened] = createSignal(false);
  const [entries, setEntries] = createSignal<AutoJoinEntry[]>([]);
  const [loading, setLoading] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [newChannel, setNewChannel] = createSignal('');
  const [newLevel, setNewLevel] = createSignal<NotifyLevel>('all');

  // Notification preferences (the caller's own, available to everyone).
  const [notifPrefs, setNotifPrefs] = createSignal<NotificationPreferences>(DEFAULT_NOTIFICATION_PREFERENCES);
  const [notifLoading, setNotifLoading] = createSignal(false);
  const [notifSaving, setNotifSaving] = createSignal(false);
  const [notifError, setNotifError] = createSignal('');

  // Dynamic runtime overrides (persisted in DB settings; empty falls back to startup flag).
  const [sessionTTL, setSessionTTL] = createSignal('');
  const [initialSessionTTL, setInitialSessionTTL] = createSignal('');
  const [presenceTimeout, setPresenceTimeout] = createSignal('');
  const [initialPresenceTimeout, setInitialPresenceTimeout] = createSignal('');
  const [alertChannel, setAlertChannel] = createSignal('');
  const [initialAlertChannel, setInitialAlertChannel] = createSignal('');
  const [maxUpload, setMaxUpload] = createSignal('');
  const [initialMaxUpload, setInitialMaxUpload] = createSignal('');
  const [shareUrl, setShareUrl] = createSignal('');
  const [initialShareUrl, setInitialShareUrl] = createSignal('');
  const [initialAutoJoin, setInitialAutoJoin] = createSignal('');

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
  // The activation report follows the policy: it is loaded with it each time.
  const [policyLoads, setPolicyLoads] = createSignal(0);

  // Roles tab state.
  const [rolesLoading, setRolesLoading] = createSignal(false);
  const [rolesError, setRolesError] = createSignal('');
  const [roles, setRoles] = createSignal<AdminRoleInfo[]>([]);

  // Archived channels tab state.
  const [archivedLoading, setArchivedLoading] = createSignal(false);
  const [archivedBusyRef, setArchivedBusyRef] = createSignal('');
  const [archivedError, setArchivedError] = createSignal('');
  const [archivedChannels, setArchivedChannels] = createSignal<Channel[]>([]);

  // Users / deactivated identities tab state.
  const [usersLoading, setUsersLoading] = createSignal(false);
  const [usersBusyName, setUsersBusyName] = createSignal('');
  const [usersError, setUsersError] = createSignal('');
  const [identities, setIdentities] = createSignal<AdminIdentityInfo[]>([]);
  const [usersStatus, setUsersStatus] = createSignal('');
  const [userFilter, setUserFilter] = createSignal('');
  // Roles saved since the last load. Kept beside the identity list so a saved
  // change does not recreate its row (and drop keyboard focus).
  const [assignedRoles, setAssignedRoles] = createSignal<Record<string, string>>({});
  const [roleBusy, setRoleBusy] = createSignal<ReadonlySet<string>>(new Set<string>());

  /** Who was signed out since the last load. */
  const [signedOut, setSignedOut] = createSignal<ReadonlySet<string>>(new Set<string>());
  const [usersAsked, setUsersAsked] = createSignal<Confirmation | null>(null);

  const roleOf = (ident: AdminIdentityInfo) => assignedRoles()[ident.username] ?? ident.role;

  const filteredIdentities = createMemo(() => {
    const query = userFilter().trim().toLowerCase();
    if (!query) return identities();
    return identities().filter((ident) =>
      [ident.username, ident.display_name ?? '', roleOf(ident), ident.type, identityTypeLabel(ident.type) ?? ''].some((field) =>
        field.toLowerCase().includes(query),
      ),
    );
  });

  const availableChannels = createMemo(() => {
    const selected = new Set(entries().map((e) => e.channel));
    return props.channels.filter((c) => c.public && !selected.has(c.name));
  });

  // Keep the "channel to add" choice on a channel that can still be added.
  createEffect(
    () => ({ avail: availableChannels(), current: newChannel() }),
    ({ avail, current }) => {
      if (avail.length === 0) {
        if (current !== '') setNewChannel('');
      } else if (!avail.some((c) => c.name === current)) {
        setNewChannel(avail[0].name);
      }
    },
  );

  async function loadPolicyState() {
    if (typeof fetch !== 'function') return;
    setPolicyLoads((n) => n + 1);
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

  async function loadPolicyAdmin() {
    try {
      await getClient().setupGrantRules();
      setPolicyAdmin(true);
    } catch {
      setPolicyAdmin(false);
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

  async function loadArchivedState() {
    if (typeof fetch !== 'function') return;
    setArchivedLoading(true);
    setArchivedError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/channels?include_archived=true`, {
        credentials: 'same-origin',
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      const data = (await res.json()) as Array<{
        uuid?: string;
        name: string;
        public: boolean;
        member: boolean;
        notify_level?: 'all' | 'mentions' | 'none';
        archived?: boolean;
        archived_at?: string;
        archived_by?: string;
      }>;
      const list = Array.isArray(data)
        ? data
            .filter((c) => Boolean(c.archived))
            .map<Channel>((c) => ({
              uuid: c.uuid,
              name: c.name,
              public: c.public,
              member: c.member,
              notifyLevel: c.notify_level,
              archived: true,
              archivedAt: c.archived_at,
              archivedBy: c.archived_by,
            }))
        : [];
      setArchivedChannels(list);
    } catch (err) {
      setArchivedError(err instanceof Error ? err.message : 'Failed to load archived channels.');
    } finally {
      setArchivedLoading(false);
    }
  }

  async function loadUsersState() {
    if (typeof fetch !== 'function') return;
    setUsersLoading(true);
    setUsersError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/admin/identities`, {
        credentials: 'same-origin',
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      const data = (await res.json()) as { identities?: AdminIdentityInfo[] };
      setIdentities(Array.isArray(data.identities) ? data.identities : []);
      setAssignedRoles({});
      setSignedOut(new Set<string>());
    } catch (err) {
      setUsersError(err instanceof Error ? err.message : 'Failed to load users.');
    } finally {
      setUsersLoading(false);
    }
  }

  async function handleUnarchiveFromSettings(ch: Channel) {
    const ref = ch.uuid || ch.name;
    if (!ref || archivedBusyRef() || typeof fetch !== 'function') return;
    setArchivedBusyRef(ref);
    setArchivedError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/channels/${encodeURIComponent(ref)}/unarchive`, {
        method: 'POST',
        credentials: 'same-origin',
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `Unarchive failed (HTTP ${res.status})`);
      }
      await loadArchivedState();
      props.onChannelsChanged?.();
    } catch (err) {
      setArchivedError(err instanceof Error ? err.message : 'Failed to unarchive channel.');
    } finally {
      setArchivedBusyRef('');
    }
  }

  async function handleToggleIdentityDeactivated(ident: AdminIdentityInfo) {
    if (!ident.username || usersBusyName() || typeof fetch !== 'function') return;
    const action = ident.deactivated ? 'reactivate' : 'deactivate';
    setUsersBusyName(ident.username);
    setUsersError('');
    try {
      const res = await fetch(
        `${getApiBaseUrl()}/api/v1/admin/identities/${encodeURIComponent(ident.username)}/${action}`,
        {
          method: 'POST',
          credentials: 'same-origin',
        },
      );
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `Action failed (HTTP ${res.status})`);
      }
      await loadUsersState();
      props.onUsersChanged?.();
    } catch (err) {
      setUsersError(err instanceof Error ? err.message : 'Failed to update identity status.');
    } finally {
      setUsersBusyName('');
    }
  }

  function askRevokeSessions({ username: name }: AdminIdentityInfo) {
    const own = name === props.currentUsername;
    setUsersAsked({
      title: own ? 'Revoke your own sessions?' : `Revoke the sessions of ${name}?`,
      text: own
        ? "You are signed out on all your devices, this one too, and all your API keys stop working for good."
        : `${name} is signed out on all devices, and all their API keys stop working for good. They can sign in again; to prevent that, deactivate the account.`,
      action: 'Revoke sessions',
      run: async () => {
        setSignedOut((prev) => new Set([...prev].filter((n) => n !== name)));
        try {
          await getClient().revokeUserSessions(name);
        } catch (err) {
          throw new Error(changeFailure(err, 'The sessions could not be revoked.'));
        }
        setSignedOut((prev) => new Set(prev).add(name));
      },
    });
  }

  async function handleRoleChange(
    ident: AdminIdentityInfo,
    select: HTMLElement & { value: string },
    role: string,
  ) {
    const name = ident.username;
    const previous = roleOf(ident);
    if (role === previous || roleBusy().has(name) || typeof fetch !== 'function') return;
    setRoleBusy((prev) => new Set(prev).add(name));
    setUsersError('');
    setUsersStatus('');
    try {
      const res = await fetch(
        `${getApiBaseUrl()}/api/v1/admin/identities/${encodeURIComponent(name)}/role`,
        {
          method: 'PUT',
          credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ role }),
        },
      );
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text.trim() || `HTTP ${res.status}`);
      }
      setAssignedRoles((prev) => ({ ...prev, [name]: role }));
      setUsersStatus(`Changed the role of ${name} to ${role}.`);
      props.onUsersChanged?.();
    } catch (err) {
      // The select already shows the rejected choice; put the saved one back.
      select.value = previous;
      const reason = err instanceof Error ? err.message : 'request failed';
      setUsersError(`Could not change the role of ${name}: ${reason}`);
    } finally {
      setRoleBusy((prev) => {
        const next = new Set(prev);
        next.delete(name);
        return next;
      });
    }
  }

  async function loadNotificationPreferences() {
    if (typeof fetch !== 'function') return;
    setNotifLoading(true);
    setNotifError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/me/notification-preferences`, {
        credentials: 'same-origin',
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      setNotifPrefs(parseNotificationPreferences(await res.json()));
    } catch (err) {
      setNotifError(err instanceof Error ? err.message : 'Failed to load notification preferences.');
    } finally {
      setNotifLoading(false);
    }
  }

  async function saveNotificationPreference(key: keyof NotificationPreferences, value: string) {
    const valid = key === 'default_channel_notify_level' ? isNotifyLevel(value) : isNotificationMode(value);
    if (!valid || notifSaving()) return;
    const previous = notifPrefs();
    if (previous[key] === value) return;
    setNotifPrefs({ ...previous, [key]: value });
    setNotifSaving(true);
    setNotifError('');
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/v1/me/notification-preferences`, {
        method: 'PUT',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ [key]: value }),
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      setNotifPrefs(parseNotificationPreferences(await res.json()));
    } catch (err) {
      setNotifPrefs(previous);
      setNotifError(err instanceof Error ? err.message : 'Failed to save notification preferences.');
    } finally {
      setNotifSaving(false);
    }
  }

  // Reload the caller's notification preferences and role each time the dialog opens.
  createEffect(
    () => props.open,
    (isOpen) => {
      if (!isOpen) return;
      loadNotificationPreferences();
      isFortAdmin().then(setFortAdmin, () => setFortAdmin(false));
    },
  );

  // Reload the server settings each time the dialog opens for an administrator.
  createEffect(
    () => props.open && canAdminister(),
    (shouldLoad) => {
      if (shouldLoad) loadServerSettings();
    },
  );

  function loadServerSettings() {
    setError('');
    setPolicyStatus('');
    setPolicyError('');
    setUsersStatus('');
    setUserFilter('');
    setLoading(true);
    setNewLevel('all');
    getClient()
      .getSettings()
      .then((settings) => {
        const autoJoin = parseAutoJoinSetting(settings['auto_join_channels']);
        setEntries(autoJoin);
        setInitialAutoJoin(serializeAutoJoinSetting(autoJoin));
        const mu = settings['media_max_upload'] ?? '';
        setMaxUpload(mu);
        setInitialMaxUpload(mu);
        const share = settings['public_share_url'] ?? '';
        setShareUrl(share);
        setInitialShareUrl(share);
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
    void loadPolicyAdmin();
    void loadRolesState();
    void loadArchivedState();
    void loadUsersState();
  }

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
      // Only when changed: a channel's own header can change the default channels meanwhile.
      const autoJoin = serializeAutoJoinSetting(entries());
      if (autoJoin !== initialAutoJoin()) {
        await client.setSetting('auto_join_channels', autoJoin);
        setInitialAutoJoin(autoJoin);
      }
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
      if (maxUpload().trim() !== initialMaxUpload().trim()) {
        await client.setSetting('media_max_upload', maxUpload().trim());
        setInitialMaxUpload(maxUpload().trim());
      }
      if (shareUrl().trim() !== initialShareUrl().trim()) {
        await client.setSetting('public_share_url', shareUrl().trim());
        setInitialShareUrl(shareUrl().trim());
        props.onShareAddressSaved?.();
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
    // No title row: the tabs are the top. The name is given only while it is open: a closed
    // dialog is display: contents, and its label would read as page text outside any landmark.
    <void-dialog
      class="sf-settings-dialog"
      size="lg"
      aria-label={props.open ? 'Settings' : undefined}
      open={props.open || undefined}
      ref={voidEvents('void-dialog', {
        'void-close': (e) => {
          // The confirmation in a tab is a dialog of its own.
          if (e.target === e.currentTarget) props.onClose();
        },
      })}
    >
      <void-dialog-body>
        <void-tabs
          value={activeTab()}
          ref={voidEvents('void-tabs', {
            'void-change': (e) => {
              // void-change bubbles: a select inside a tab panel is not a tab switch.
              if (e.target !== e.currentTarget) return;
              setActiveTab(e.detail.value);
              if (e.detail.value === 'notifications') setNotificationsOpened(true);
            },
          })}
        >
          <void-tabs-list>
            <void-tabs-trigger value="preferences">Preferences</void-tabs-trigger>
            <void-tabs-trigger value="notifications">Notifications</void-tabs-trigger>
            <Show when={managedMedia()}>
              <void-tabs-trigger value="emojis">Emojis</void-tabs-trigger>
            </Show>
            <void-tabs-trigger value="groups">Groups</void-tabs-trigger>
            <void-tabs-trigger value="handles">Handles</void-tabs-trigger>
            <void-tabs-trigger value="webhooks">Webhooks</void-tabs-trigger>
            <Show when={canAdminister()}>
              <void-tabs-trigger value="keys">API Keys</void-tabs-trigger>
            </Show>
            <Show when={canAdminister() || fortAdmin()}>
              <void-tabs-trigger value="general">Server</void-tabs-trigger>
            </Show>
            <Show when={canAdminister()}>
              <void-tabs-trigger value="archived">Archived</void-tabs-trigger>
              <void-tabs-trigger value="users">Users</void-tabs-trigger>
              <void-tabs-trigger value="policy">Policy</void-tabs-trigger>
              <Show when={policyAdmin()}>
                <void-tabs-trigger value="setup-grants">Setup grants</void-tabs-trigger>
              </Show>
              <void-tabs-trigger value="roles">Roles</void-tabs-trigger>
            </Show>
          </void-tabs-list>

          <void-tabs-content value="preferences">
            <void-rows class="sf-settings__rows">
              <void-row>
                <void-row-text>
                  <span>Image size</span>
                  <span data-void-type="caption">How large images are in messages, on this device.</span>
                </void-row-text>
                <void-segmented-control
                  aria-label="Image size"
                  value={imageSize()}
                  ref={voidEvents('void-segmented-control', {
                    'void-change': (e) => setImageSize(parseImageSize(e.detail.value)),
                  })}
                >
                  <For each={IMAGE_SIZES}>
                    {(size) => (
                      <void-segmented-control-item value={size.value}>{size.label}</void-segmented-control-item>
                    )}
                  </For>
                </void-segmented-control>
              </void-row>
              <void-row>
                <void-row-text>
                  <span>Link previews</span>
                  <span data-void-type="caption">Show preview cards for links in messages, on this device.</span>
                </void-row-text>
                <void-switch
                  aria-label="Link previews"
                  checked={showLinkPreviews() || undefined}
                  data-testid="link-previews-setting"
                  ref={voidEvents('void-switch', { 'void-change': (e) => setShowLinkPreviews(e.detail.checked) })}
                />
              </void-row>
              <Show when={props.open && activeTab() === 'preferences'}>
                <MarkMeAwayRow />
              </Show>
              <void-row>
                <void-row-text>
                  <span>Live search while typing in cards</span>
                  <span data-void-type="caption">Sends text you type in card search fields to the card's agent before you press Enter or Submit.</span>
                </void-row-text>
                <void-switch
                  aria-label="Live search while typing in cards"
                  checked={liveSearch() || undefined}
                  data-testid="live-search-setting"
                  ref={voidEvents('void-switch', { 'void-change': (e) => setLiveSearch(e.detail.checked) })}
                />
              </void-row>
            </void-rows>
          </void-tabs-content>

          <void-tabs-content value="notifications">
            <void-stack gap="inside">
              <h4 class="sf-settings__section-title">Devices</h4>
              <div class="sf-settings__desc">
                What wakes this account on each kind of device. Muted channels stay muted; DMs, @mentions and
                alerts always notify unless set to Nothing. Changes apply at once, also to devices already connected.
              </div>

              <Show when={notifError()}>
                <void-alert color="error">
                  <void-alert-description>{notifError()}</void-alert-description>
                </void-alert>
              </Show>

              <Show
                when={!notifLoading()}
                fallback={
                  <void-stack gap="tight">
                    <void-skeleton shape="text" />
                    <void-skeleton shape="text" />
                  </void-stack>
                }
              >
                <div class="sf-settings__grid sf-settings__grid--wide">
                  <For each={NOTIFICATION_FIELDS}>
                    {(field) => (
                      <void-field label={field.label}>
                        <void-select
                          size="sm"
                          aria-label={field.label}
                          value={notifPrefs()[field.key]}
                          ref={voidEvents('void-select', {
                            'void-change': (e) => {
                              void saveNotificationPreference(field.key, e.detail.value);
                            },
                          })}
                        >
                          <select value={notifPrefs()[field.key]} disabled={notifSaving()}>
                            <For each={field.options}>
                              {(option) => <option value={option.value}>{option.label}</option>}
                            </For>
                          </select>
                        </void-select>
                        <void-field-helper>{field.helper}</void-field-helper>
                      </void-field>
                    )}
                  </For>
                </div>
              </Show>

              <Show when={props.open && notificationsOpened() && props.onChannelNotify}>
                {(save) => <ChannelNotifySettings channels={props.channels} onChange={save()} />}
              </Show>
            </void-stack>
          </void-tabs-content>

          <Show when={managedMedia()}>
            {(store) => (
              <void-tabs-content value="emojis">
                <Show when={props.open && activeTab() === 'emojis'}>
                  <CustomMediaSettings store={store()} canSetLimits={props.canSetLimits} />
                </Show>
              </void-tabs-content>
            )}
          </Show>

          <void-tabs-content value="groups">
            <Show when={props.open && activeTab() === 'groups'}>
              <MentionGroupsSettings
                users={props.users ?? []}
                currentUsername={props.currentUsername ?? ''}
                onChanged={props.onGroupsChanged}
              />
            </Show>
          </void-tabs-content>

          <void-tabs-content value="handles">
            <Show when={props.open && activeTab() === 'handles'}>
              <RoleHandlesSettings currentUsername={props.currentUsername ?? ''} canManage={canAdminister()} />
            </Show>
          </void-tabs-content>

          <void-tabs-content value="webhooks">
            <Show when={props.open && activeTab() === 'webhooks'}>
              <WebhooksSettings />
            </Show>
          </void-tabs-content>

          <Show when={canAdminister()}>
            <void-tabs-content value="keys">
              <Show when={props.open && activeTab() === 'keys' && props.currentUsername}>
                {(name) => <ApiKeysSettings currentUsername={name()} />}
              </Show>
            </void-tabs-content>

          </Show>

          <Show when={canAdminister() || fortAdmin()}>
            <void-tabs-content value="general">
              <void-stack gap="inside" class="sf-settings-server">
                <Show when={props.open && activeTab() === 'general' && fortAdmin()}>
                  <AutoAwayPolicyRows />
                </Show>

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

                <Show when={canAdminister() && !loading()}>
                  <h4 class="sf-settings__section-title">Default Channels</h4>
                  <div class="sf-settings__desc">
                    Public channels a new user or agent joins when first connecting, and their initial watch level. Nobody already here is added.
                  </div>

                  <Show
                    when={entries().length > 0}
                    fallback={<div class="sf-muted">No default channels.</div>}
                  >
                    <void-stack gap="tight">
                      <For each={entries()}>
                        {(entry) => (
                          <div class="sf-settings__row sf-settings__row--channel">
                            <span class="sf-settings__channel">#{entry.channel}</span>
                            <void-select
                              aria-label={`Notification level for #${entry.channel}`}
                              value={entry.level}
                              ref={voidEvents('void-select', {
                                'void-change': (e) => {
                                  const v = e.detail.value as NotifyLevel;
                                  if (VALID_LEVELS.has(v)) updateLevel(entry.channel, v);
                                },
                              })}
                            >
                              <select value={entry.level}>
                                <option value="all">All messages</option>
                                <option value="mentions">Mentions only</option>
                                <option value="none">Muted (none)</option>
                              </select>
                            </void-select>
                            <void-tooltip>
                              <void-tooltip-trigger>
                                <void-button
                                  variant="outline"
                                  aria-label={`Remove #${entry.channel}`}
                                  ref={voidEvents('void-button', { 'void-click': () => removeChannel(entry.channel) })}
                                >
                                  <CloseIcon class="sf-settings__remove-icon" />
                                </void-button>
                              </void-tooltip-trigger>
                              <void-tooltip-content>{`Remove #${entry.channel}`}</void-tooltip-content>
                            </void-tooltip>
                          </div>
                        )}
                      </For>
                    </void-stack>
                  </Show>

                  <Show when={availableChannels().length > 0}>
                    <div class="sf-settings__add">
                      <void-select
                        aria-label="Channel to add"
                        value={newChannel()}
                        ref={voidEvents('void-select', { 'void-change': (e) => setNewChannel(e.detail.value) })}
                      >
                        <select value={newChannel()}>
                          <For each={availableChannels()}>
                            {(ch) => <option value={ch.name}>#{ch.name}</option>}
                          </For>
                        </select>
                      </void-select>
                      <void-select
                        aria-label="Initial watch level"
                        value={newLevel()}
                        ref={voidEvents('void-select', {
                          'void-change': (e) => {
                            const v = e.detail.value as NotifyLevel;
                            if (VALID_LEVELS.has(v)) setNewLevel(v);
                          },
                        })}
                      >
                        <select value={newLevel()}>
                          <option value="all">All messages</option>
                          <option value="mentions">Mentions only</option>
                          <option value="none">Muted (none)</option>
                        </select>
                      </void-select>
                      <void-button variant="outline" ref={voidEvents('void-button', { 'void-click': addChannel })}>
                        Add
                      </void-button>
                    </div>
                  </Show>

                  <h4 class="sf-settings__section-title sf-settings__section-title--next">Runtime Overrides</h4>
                  <div class="sf-settings__desc">
                    Override daemon startup flags live in the database. Leave a field empty to fall back to the server startup flag.
                  </div>

                  <div class="sf-settings__grid">
                    <void-field label="Session TTL">
                      <void-input
                        name="session_ttl"
                        placeholder="168h (server default)"
                        value={sessionTTL()}
                        ref={voidEvents('void-input', { 'void-input': (e) => setSessionTTL(e.detail.value) })}
                      />
                      <void-field-helper>Duration &ge; 1m (e.g. 168h)</void-field-helper>
                    </void-field>

                    <void-field label="Presence Timeout">
                      <void-input
                        name="presence_timeout"
                        placeholder="20s (server default)"
                        value={presenceTimeout()}
                        ref={voidEvents('void-input', { 'void-input': (e) => setPresenceTimeout(e.detail.value) })}
                      />
                      <void-field-helper>Duration &ge; 5s (e.g. 20s)</void-field-helper>
                    </void-field>

                    <void-field label="Alertmanager Channel">
                      <void-input
                        name="alertmanager_channel"
                        placeholder="alerts (server default)"
                        value={alertChannel()}
                        ref={voidEvents('void-input', { 'void-input': (e) => setAlertChannel(e.detail.value) })}
                      />
                      <void-field-helper>Target channel for webhook alerts</void-field-helper>
                    </void-field>

                    <void-field label="Max Upload Size">
                      <void-input
                        name="media_max_upload"
                        placeholder="50MiB (server default)"
                        value={maxUpload()}
                        ref={voidEvents('void-input', { 'void-input': (e) => setMaxUpload(e.detail.value) })}
                      />
                      <void-field-helper>Largest attachment (e.g. 100MiB)</void-field-helper>
                    </void-field>

                    <void-field label="Public Link Address">
                      <void-input
                        name="public_share_url"
                        placeholder="https://chat.example.com"
                        value={shareUrl()}
                        ref={voidEvents('void-input', { 'void-input': (e) => setShareUrl(e.detail.value) })}
                      />
                      <void-field-helper>Where public file links point. They are off without an address here or in --public-share-url.</void-field-helper>
                    </void-field>
                  </div>
                </Show>
              </void-stack>
            </void-tabs-content>

          </Show>

          <Show when={canAdminister()}>
            <void-tabs-content value="policy">
              <void-stack gap="inside">
                <PolicyActivation open={props.open} policyLoads={policyLoads()} onChanged={() => void loadPolicyState()} />

                <void-divider />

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
                    ref={voidEvents('void-textarea', { 'void-input': (e) => setPolicyRaw(e.detail.value) })}
                  />
                </void-field>

                <void-field label="Revision Note">
                  <void-input
                    size="sm"
                    name="policy_note"
                    placeholder="Describe policy change"
                    value={policyNote()}
                    ref={voidEvents('void-input', { 'void-input': (e) => setPolicyNote(e.detail.value) })}
                  />
                  <void-field-helper>Optional change note stored with DB policy revisions</void-field-helper>
                </void-field>

                <void-actions>
                  <void-button
                    size="sm"
                    variant="outline"
                    disabled={policyBusy() || !policyRaw().trim() || undefined}
                    ref={voidEvents('void-button', { 'void-click': () => void handleValidatePolicy() })}
                  >
                    Validate
                  </void-button>
                  <Show when={policySource() === 'file'}>
                    <void-button
                      size="sm"
                      variant="filled"
                      disabled={policyBusy() || undefined}
                      ref={voidEvents('void-button', { 'void-click': () => void handleImportPolicy() })}
                    >
                      Import file to DB
                    </void-button>
                  </Show>
                  <Show when={policySource() !== 'file'}>
                    <void-button
                      size="sm"
                      variant="filled"
                      disabled={policyBusy() || !policyRaw().trim() || undefined}
                      ref={voidEvents('void-button', { 'void-click': () => void handleSavePolicy() })}
                    >
                      Save Policy
                    </void-button>
                  </Show>
                </void-actions>

                <void-divider />

                <Show when={props.open && activeTab() === 'policy'}>
                  <PolicyRevisions policyLoads={policyLoads()} />
                </Show>
              </void-stack>
            </void-tabs-content>

            <Show when={policyAdmin()}>
              <void-tabs-content value="setup-grants">
                <Show when={props.open && activeTab() === 'setup-grants'}>
                  <SetupGrantsSettings
                    services={identities().filter((i) => i.type === 'service' && !i.deactivated).map((i) => i.username)}
                    channels={props.channels}
                  />
                </Show>
              </void-tabs-content>
            </Show>

            <void-tabs-content value="archived">
              <void-stack gap="inside">
                <div class="sf-settings__desc">
                  Archived channels are hidden from the sidebar and read-only. You can inspect message history or unarchive them here.
                </div>

                <Show when={archivedError()}>
                  <void-alert color="error">
                    <void-alert-description>{archivedError()}</void-alert-description>
                  </void-alert>
                </Show>

                <Show when={archivedLoading()}>
                  <void-skeleton shape="text" />
                </Show>

                <Show when={!archivedLoading() && archivedChannels().length === 0 && !archivedError()}>
                  <div class="sf-muted">No archived channels.</div>
                </Show>

                <void-stack gap="tight">
                  <For each={archivedChannels()}>
                    {(ch) => {
                      const ref = () => ch.uuid || ch.name;
                      return (
                        <div class="sf-archived__row">
                          <span class="sf-settings__channel">#{ch.name}</span>
                          <Show when={!ch.public}>
                            <void-badge size="sm" variant="outline">Private</void-badge>
                          </Show>
                          <Show when={ch.archivedBy}>
                            <span class="sf-muted">by {ch.archivedBy}</span>
                          </Show>
                          <Show when={props.onViewArchivedChannel}>
                            <void-button
                              size="sm"
                              variant="ghost"
                              ref={voidEvents('void-button', { 'void-click': () => props.onViewArchivedChannel?.(ch) })}
                            >
                              View
                            </void-button>
                          </Show>
                          <void-button
                            size="sm"
                            variant="outline"
                            disabled={archivedBusyRef() === ref() || undefined}
                            ref={voidEvents('void-button', { 'void-click': () => void handleUnarchiveFromSettings(ch) })}
                          >
                            {archivedBusyRef() === ref() ? 'Unarchiving…' : 'Unarchive'}
                          </void-button>
                        </div>
                      );
                    }}
                  </For>
                </void-stack>
              </void-stack>
            </void-tabs-content>

            <void-tabs-content value="users">
              <void-stack gap="inside">
                <div class="sf-settings__desc">
                  Deactivated accounts cannot authenticate or receive @mentions and are hidden from autocomplete while retaining historical message attribution.
                </div>

                <Show when={usersError()}>
                  <void-alert color="error">
                    <void-alert-description>{usersError()}</void-alert-description>
                  </void-alert>
                </Show>

                <Show when={usersStatus()}>
                  <void-alert color="success">
                    <void-alert-description>{usersStatus()}</void-alert-description>
                  </void-alert>
                </Show>

                <Show when={usersLoading()}>
                  <void-skeleton shape="text" />
                </Show>

                <void-field label="Filter users">
                  <void-input
                    size="sm"
                    name="user_filter"
                    value={userFilter()}
                    ref={voidEvents('void-input', { 'void-input': (e) => setUserFilter(e.detail.value) })}
                  />
                  <void-field-helper>Match username, display name, role or type</void-field-helper>
                </void-field>

                <Show when={!usersLoading() && identities().length === 0 && !usersError()}>
                  <div class="sf-muted">No identities returned.</div>
                </Show>

                <Show when={identities().length > 0 && filteredIdentities().length === 0}>
                  <div class="sf-muted">No users match the filter.</div>
                </Show>

                <void-stack gap="tight">
                  <For each={filteredIdentities()}>
                    {(ident) => (
                      <div class="sf-users__row">
                        <span class="sf-settings__channel">
                          {ident.username}
                          <Show when={ident.display_name && ident.display_name !== ident.username}>
                            <span class="sf-muted"> {ident.display_name}</span>
                          </Show>
                        </span>
                        <IdentityBadge type={ident.type} showUsers />
                        <Show
                          when={roles().length > 0}
                          fallback={<void-badge size="sm" variant="outline">{roleOf(ident)}</void-badge>}
                        >
                          <void-select
                            size="sm"
                            aria-label={`Role for ${ident.username}`}
                            value={roleOf(ident)}
                            ref={voidEvents('void-select', {
                              'void-change': (e) =>
                                void handleRoleChange(
                                  ident,
                                  e.currentTarget as HTMLElement & { value: string },
                                  e.detail.value,
                                ),
                            })}
                          >
                            <select disabled={roleBusy().has(ident.username)}>
                              <Show when={!roles().some((r) => r.name === ident.role)}>
                                <option value={ident.role}>{ident.role}</option>
                              </Show>
                              <For each={roles()}>
                                {(r) => <option value={r.name}>{r.name}</option>}
                              </For>
                            </select>
                          </void-select>
                        </Show>
                        <Show when={ident.deactivated}>
                          <void-badge size="sm" color="warning">Deactivated</void-badge>
                        </Show>
                        <span class="sf-directory__actions">
                          <void-button
                            size="sm"
                            variant="outline"
                            disabled={usersBusyName() === ident.username || undefined}
                            ref={voidEvents('void-button', { 'void-click': () => void handleToggleIdentityDeactivated(ident) })}
                          >
                            {usersBusyName() === ident.username
                              ? 'Updating…'
                              : ident.deactivated
                                ? 'Reactivate'
                                : 'Deactivate'}
                          </void-button>
                          <void-button
                            size="sm"
                            variant="outline"
                            aria-label={`Revoke sessions of ${ident.username}`}
                            ref={voidEvents('void-button', { 'void-click': () => askRevokeSessions(ident) })}
                          >
                            Revoke sessions
                          </void-button>
                        </span>
                        <span class="sf-users__result" role="status">
                          {signedOut().has(ident.username) ? `Revoked all sessions and API keys of ${ident.username}.` : ''}
                        </span>
                      </div>
                    )}
                  </For>
                </void-stack>
                <Show when={props.open && activeTab() === 'users'}>
                  <ConfirmDialog asked={usersAsked()} onClose={() => setUsersAsked(null)} />
                </Show>
              </void-stack>
            </void-tabs-content>

            <void-tabs-content value="roles">
              <void-stack gap="inside">
                <div class="sf-settings__desc">
                  Built-in and custom RBAC roles. super_admin is protected from deletion, demotion, and non-super_admin mutation.
                  To change someone's role, use the Users tab.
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
          </Show>
        </void-tabs>
      </void-dialog-body>
      <void-dialog-actions>
        <Show
          when={canAdminister() && !SAVED_AT_ONCE.has(activeTab())}
          fallback={
            <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
              Close
            </void-button>
          }
        >
          <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
            Cancel
          </void-button>
          <void-button
            variant="filled"
            disabled={loading() || saving() || activeTab() !== 'general' || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void handleSave() })}
          >
            {saving() ? 'Saving…' : 'Save'}
          </void-button>
        </Show>
      </void-dialog-actions>
    </void-dialog>
  );
}
