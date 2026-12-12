// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type { SharkfinClient, Channel, ChannelArchived, ChannelRenamed, DM } from '@workfort/sharkfin-client';

export function createChannelStore(client: SharkfinClient) {
  const [channels, setRawChannels] = createSignal<Channel[]>([]);
  const [activeChannel, setRawActiveChannel] = createSignal('');
  const [activeChannelUUID, setActiveChannelUUID] = createSignal('');
  const [archivedPreview, setArchivedPreview] = createSignal<Channel | null>(null);
  const [dms, setDms] = createSignal<DM[]>([]);

  function setActiveChannel(name: string) {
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
    setArchivedPreview({ ...ch, archived: true });
    setRawActiveChannel(ch.name);
    setActiveChannelUUID(ch.uuid ?? '');
  }

  function setChannels(next: Channel[] | ((prev: Channel[]) => Channel[])) {
    const updated = typeof next === 'function' ? next(channels()) : next;
    setRawChannels(updated);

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

  // Fetch initial data.
  client.channels().then(setChannels).catch(() => {});
  client.dmList().then(setDms).catch(() => {});

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    setRawChannels((prev) =>
      prev.map((ch) =>
        (ev.uuid && ch.uuid === ev.uuid) || ch.name === ev.oldName
          ? { ...ch, name: ev.newName, uuid: ev.uuid || ch.uuid }
          : ch,
      ),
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
      return;
    }
    const preview = archivedPreview();
    if (preview && ((ev.uuid && preview.uuid === ev.uuid) || preview.name === ev.name)) {
      setArchivedPreview(null);
    }
    client.channels().then(setChannels).catch(() => {});
  };
  client.on?.('channel.renamed', onRenamed);
  client.on?.('channel.archived', onArchived);
  onCleanup(() => {
    client.off?.('channel.renamed', onRenamed);
    client.off?.('channel.archived', onArchived);
  });

  return {
    channels,
    activeChannel,
    setActiveChannel,
    dms,
    setChannels,
    setDms,
    archivedPreview,
    openArchivedChannel,
  };
}
