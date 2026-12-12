// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type { SharkfinClient, Channel, ChannelRenamed, DM } from '@workfort/sharkfin-client';

export function createChannelStore(client: SharkfinClient) {
  const [channels, setChannels] = createSignal<Channel[]>([]);
  const [activeChannel, setActiveChannel] = createSignal('');
  const [dms, setDms] = createSignal<DM[]>([]);

  // Fetch initial data.
  client.channels().then(setChannels).catch(() => {});
  client.dmList().then(setDms).catch(() => {});

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    setChannels((prev) =>
      prev.map((ch) =>
        (ev.uuid && ch.uuid === ev.uuid) || ch.name === ev.oldName
          ? { ...ch, name: ev.newName, uuid: ev.uuid || ch.uuid }
          : ch,
      ),
    );
    if (activeChannel() === ev.oldName) {
      setActiveChannel(ev.newName);
    }
  };
  client.on?.('channel.renamed', onRenamed);
  onCleanup(() => client.off?.('channel.renamed', onRenamed));

  return { channels, activeChannel, setActiveChannel, dms, setChannels, setDms };
}
