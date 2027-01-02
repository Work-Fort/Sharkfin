// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type {
  BroadcastMessage,
  SharkfinClient,
  Channel,
  ChannelTeam,
  ChannelAliasesUpdated,
  ChannelArchived,
  ChannelRenamed,
  ChannelStarred,
  ChannelUpdated,
  DM,
  NotifyLevel,
} from '@workfort/sharkfin-client';

/**
 * A channel's aliases after a rename from `oldName` to `newName`: the old name joins the list and
 * the new one leaves it (a round trip a -> b -> a), deduplicated. A server-supplied list wins.
 */
function renamedAliases(ch: Channel, ev: ChannelRenamed): string[] {
  if (Array.isArray(ev.aliases)) return ev.aliases;
  const newKey = ev.newName.toLowerCase();
  const oldKey = ev.oldName.toLowerCase();
  const next = (ch.aliases ?? []).filter((a) => a.toLowerCase() !== newKey);
  if (oldKey !== newKey && !next.some((a) => a.toLowerCase() === oldKey)) next.push(oldKey);
  return next.sort();
}

/** One change of a channel's notification settings; what is left out stays as it is. */
export interface NotifyChange {
  level?: NotifyLevel;
  critical?: boolean;
}

/** Whether two values from the server say the same. A field that is undefined counts as absent. */
function sameData(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || !a || !b) return false;
  const [x, y] = [a as Record<string, unknown>, b as Record<string, unknown>];
  return [...new Set([...Object.keys(x), ...Object.keys(y)])].every((key) => sameData(x[key], y[key]));
}

/**
 * The new list with the previous objects of the channels that did not change. Rows are keyed by them, so a refresh
 * leaves a row, and what is open or focused in it, in place.
 */
function reuseChannels(previous: Channel[], next: Channel[]): Channel[] {
  const keyOf = (ch: Channel) => ch.uuid || ch.name;
  const before = new Map(previous.map((ch) => [keyOf(ch), ch]));
  return next.map((ch) => {
    const old = before.get(keyOf(ch));
    return old && sameData(old, ch) ? old : ch;
  });
}

export function createChannelStore(client: SharkfinClient) {
  const [channels, setRawChannels] = createSignal<Channel[]>([]);
  /** Whether the first channel list has come, or failed to. Until then an empty list says nothing. */
  const [loaded, setLoaded] = createSignal(false);
  const [activeChannel, setRawActiveChannel] = createSignal('');
  const [activeChannelUUID, setActiveChannelUUID] = createSignal('');
  const [archivedPreview, setArchivedPreview] = createSignal<Channel | null>(null);
  const [dms, setDms] = createSignal<DM[]>([]);
  /** The teams the signed-in person is in; empty without team data. */
  const [myTeams, setMyTeams] = createSignal<ChannelTeam[]>([]);
  // Main view: a single conversation, the cross-channel Latest feed, the Stats page, the Storage page or Decisions.
  const [activeView, setActiveView] = createSignal<'channel' | 'feed' | 'stats' | 'storage' | 'decisions'>('channel');

  /** Show the Latest feed. The last conversation stays remembered but inactive. */
  function openLatestFeed() {
    setActiveView('feed');
  }

  /** Show the Stats page, remembering the last conversation as openLatestFeed does. */
  function openStats() {
    setActiveView('stats');
  }

  /** Show the Storage page, remembering the last conversation as openLatestFeed does. */
  function openStorage() {
    setActiveView('storage');
  }

  /** Show Decisions, remembering the last conversation as openLatestFeed does. */
  function openDecisions() {
    setActiveView('decisions');
  }

  /** Whether the message search is open. The sidebar opens it, and the chat shows it. */
  const [searchOpen, setSearchOpen] = createSignal(false);

  /**
   * The conversation whose read cursor may advance: none while the Latest feed
   * or the Stats or Storage page is shown, so browsing those never marks anything read.
   */
  const readableChannel = () => (activeView() === 'channel' ? activeChannel() : '');

  function setActiveChannel(name: string) {
    setActiveView('channel');
    setRawActiveChannel(name);
    if (!name) {
      setActiveChannelUUID('');
      setArchivedPreview(null);
      return;
    }
    const preview = archivedPreview();
    if (preview && preview.name !== name) {
      setArchivedPreview(null);
    }
    const found = channels().find((c) => c.name === name);
    setActiveChannelUUID(found?.uuid ?? preview?.uuid ?? '');
  }

  function openArchivedChannel(ch: Channel) {
    setActiveView('channel');
    setArchivedPreview({ ...ch, archived: true });
    setRawActiveChannel(ch.name);
    setActiveChannelUUID(ch.uuid ?? '');
  }

  function setChannels(next: Channel[] | ((prev: Channel[]) => Channel[])) {
    // Reads lag writes, so take the list being written rather than channels().
    let updated: Channel[] = [];
    setRawChannels((prev) => (updated = reuseChannels(prev, typeof next === 'function' ? next(prev) : next)));

    const curName = activeChannel();
    if (!curName) return;
    if (dms().some((d) => d.channel === curName)) return;
    const preview = archivedPreview();
    if (preview && preview.name === curName) return;

    const matchedByName = updated.find((c) => c.name === curName);
    if (matchedByName) {
      if (matchedByName.uuid) setActiveChannelUUID(matchedByName.uuid);
      return;
    }

    const curUUID = activeChannelUUID();
    if (curUUID) {
      const matchedByUUID = updated.find((c) => c.uuid === curUUID);
      if (matchedByUUID) {
        setRawActiveChannel(matchedByUUID.name);
        return;
      }
    }

    if (updated.length > 0) {
      const joined = updated.find((c) => c.member);
      const fallback = joined ?? updated[0];
      setRawActiveChannel(fallback.name);
      setActiveChannelUUID(fallback.uuid ?? '');
    } else {
      setRawActiveChannel('');
      setActiveChannelUUID('');
    }
  }

  function applyStar(ref: { channel: string; uuid?: string }, starred: boolean) {
    const matches = (ch: Channel) => Boolean(ref.uuid && ch.uuid === ref.uuid) || ch.name === ref.channel;
    const update = (ch: Channel) => (matches(ch) && Boolean(ch.starred) !== starred ? { ...ch, starred } : ch);
    setRawChannels((prev) => prev.map(update));
    setArchivedPreview((prev) => (prev ? update(prev) : prev));
    setDms((prev) =>
      prev.map((d) =>
        d.channel === ref.channel && Boolean(d.starred) !== starred ? { ...d, starred } : d,
      ),
    );
  }

  const isStarred = (channel: string): boolean =>
    Boolean(
      channels().find((c) => c.name === channel)?.starred ??
        dms().find((d) => d.channel === channel)?.starred ??
        (archivedPreview()?.name === channel && archivedPreview()?.starred),
    );

  const starRequests = new Map<string, number>();

  /** Stars or unstars a channel or DM, updating the UI before the server replies. */
  async function setChannelStarred(channel: string, starred: boolean): Promise<void> {
    const previous = isStarred(channel);
    const seq = (starRequests.get(channel) ?? 0) + 1;
    starRequests.set(channel, seq);
    applyStar({ channel }, starred);
    try {
      await client.setChannelStarred(channel, starred);
    } catch (err) {
      // A newer toggle owns the state now.
      if (starRequests.get(channel) === seq) applyStar({ channel }, previous);
      throw err;
    }
  }

  /** Unanswered saves per channel and setting, with the value the server last had. */
  const notifySaves = new Map<string, { open: number; saved: unknown }>();

  async function saveNotifySetting<K extends 'notifyLevel' | 'notifyCritical'>(
    ch: Channel,
    field: K,
    value: Channel[K],
    save: () => Promise<unknown>,
  ): Promise<void> {
    const matches = (c: Channel) => (ch.uuid ? c.uuid === ch.uuid : c.name === ch.name);
    const show = (v: Channel[K]) =>
      setRawChannels((prev) => prev.map((c) => (matches(c) && c[field] !== v ? { ...c, [field]: v } : c)));
    const key = `${field} ${ch.uuid || ch.name}`;
    const state = notifySaves.get(key) ?? { open: 0, saved: (channels().find(matches) ?? ch)[field] };
    notifySaves.set(key, state);
    state.open++;
    show(value);
    try {
      await save();
      state.saved = value;
    } finally {
      // With a newer change still open, that one decides what is shown.
      if (--state.open === 0) {
        notifySaves.delete(key);
        show(state.saved as Channel[K]);
      }
    }
  }

  /**
   * Changes a channel's notification settings, updating the UI before the server replies. Rejects,
   * with the saved settings back in place, when the server refuses.
   */
  async function setChannelNotify(ch: Channel, change: NotifyChange): Promise<void> {
    const { level, critical } = change;
    const saves: Promise<void>[] = [];
    if (level !== undefined) {
      saves.push(saveNotifySetting(ch, 'notifyLevel', level, () => client.setChannelNotify(ch.name, level)));
    }
    if (critical !== undefined) {
      saves.push(
        saveNotifySetting(ch, 'notifyCritical', critical, () =>
          client.setChannelNotify(ch.name, undefined, { notifyCritical: critical }),
        ),
      );
    }
    await Promise.all(saves);
  }

  let channelRequests = 0;
  let channelsShown = 0;

  /** Fetches the channel list. An answer older than the list already shown is dropped. */
  async function refreshChannels(): Promise<void> {
    const seq = ++channelRequests;
    const next = await client.channels();
    if (seq <= channelsShown) return;
    channelsShown = seq;
    setChannels(next);
    setLoaded(true);
  }

  let dmRequests = 0;
  let dmsShown = 0;

  /** Fetches the DM list, dropping late answers as refreshChannels does. */
  async function refreshDms(): Promise<void> {
    const seq = ++dmRequests;
    const next = await client.dmList();
    if (seq <= dmsShown) return;
    dmsShown = seq;
    setDms(next);
  }

  function refreshMyTeams() {
    client.myTeams?.().then(setMyTeams).catch(() => {});
  }

  // Fetch initial data.
  refreshChannels().catch(() => setLoaded(true));
  refreshDms().catch(() => {});
  refreshMyTeams();

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    setRawChannels((prev) =>
      prev.map((ch) => {
        if ((ev.uuid && ch.uuid === ev.uuid) || ch.name === ev.oldName) {
          return { ...ch, name: ev.newName, uuid: ev.uuid || ch.uuid, aliases: renamedAliases(ch, ev) };
        }
        // Sub-channels are grouped by their parent's name.
        const isSub = ev.uuid && ch.parentUuid ? ch.parentUuid === ev.uuid : ch.parentName === ev.oldName;
        return isSub ? { ...ch, parentName: ev.newName } : ch;
      }),
    );
    if (
      activeChannel() === ev.oldName ||
      (ev.uuid && activeChannelUUID() === ev.uuid)
    ) {
      setRawActiveChannel(ev.newName);
      if (ev.uuid) setActiveChannelUUID(ev.uuid);
    }
  };
  const onArchived = (raw: unknown) => {
    const ev = raw as ChannelArchived;
    if (ev.archived) {
      const next = channels().filter(
        (ch) => !((ev.uuid && ch.uuid === ev.uuid) || ch.name === ev.name),
      );
      setChannels(next);
      // An answer still on its way may have the channel in it: replace it with a new one.
      if (channelRequests > channelsShown) {
        channelsShown = channelRequests;
        refreshChannels().catch(() => {});
      }
      return;
    }
    const preview = archivedPreview();
    if (preview && ((ev.uuid && preview.uuid === ev.uuid) || preview.name === ev.name)) {
      setArchivedPreview(null);
    }
    refreshChannels().catch(() => {});
  };
  const onUpdated = (raw: unknown) => {
    const ev = raw as ChannelUpdated;
    setRawChannels((prev) =>
      prev.map((ch) =>
        (ev.uuid && ch.uuid === ev.uuid) || (!ev.uuid && ch.name === ev.name) ? { ...ch, public: ev.public, default: ev.default } : ch,
      ),
    );
    // The server knows whether this user can still (or now) see the channel.
    refreshChannels().catch(() => {});
    // A channel of a team we don't know as ours may be the first of a new team.
    const team = ev.team;
    if (team && !myTeams().some((t) => t.id === team.id)) refreshMyTeams();
  };
  const onMessage = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    if (msg.channelType !== 'dm' || dms().some((d) => d.channel === msg.channel)) return;
    refreshDms().catch(() => {});
  };
  const onAliases = (raw: unknown) => {
    const ev = raw as ChannelAliasesUpdated;
    const aliases = Array.isArray(ev.aliases) ? ev.aliases : [];
    setRawChannels((prev) =>
      prev.map((ch) =>
        (ev.uuid && ch.uuid === ev.uuid) || (!ev.uuid && ch.name === ev.name) ? { ...ch, aliases } : ch,
      ),
    );
  };
  const onStarred = (raw: unknown) => {
    const ev = raw as ChannelStarred;
    applyStar(ev, ev.starred);
  };
  client.on?.('channel.starred', onStarred);
  client.on?.('channel.renamed', onRenamed);
  client.on?.('channel.updated', onUpdated);
  client.on?.('channel.aliases', onAliases);
  client.on?.('channel.archived', onArchived);
  client.on?.('message', onMessage);
  onCleanup(() => {
    client.off?.('channel.starred', onStarred);
    client.off?.('channel.renamed', onRenamed);
    client.off?.('channel.updated', onUpdated);
    client.off?.('channel.aliases', onAliases);
    client.off?.('channel.archived', onArchived);
    client.off?.('message', onMessage);
  });

  return {
    channels,
    loaded,
    activeChannel,
    setActiveChannel,
    activeView,
    openLatestFeed,
    openStats,
    openStorage,
    openDecisions,
    searchOpen,
    setSearchOpen,
    readableChannel,
    dms,
    myTeams,
    refreshMyTeams,
    refreshChannels,
    refreshDms,
    setChannels,
    setDms,
    archivedPreview,
    openArchivedChannel,
    setChannelStarred,
    setChannelNotify,
  };
}
