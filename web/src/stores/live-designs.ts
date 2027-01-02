// SPDX-License-Identifier: Apache-2.0
import { createEffect, createMemo, createSignal, onCleanup, type Accessor } from 'solid-js';
import type { LiveDesignChanged, LiveDesignSession, SharkfinClient } from '@workfort/sharkfin-client';
import { sortDesigns, supersedesDesign, type DesignFile } from '../lib/live-design';

/**
 * The live designs of the channels on show, and which of them each channel's pane shows. A pane opens only when the
 * reader opens a design, and shows that one until they pick another or close it.
 */
export function createLiveDesignStore(client: SharkfinClient, activeChannel: Accessor<string>, connected: Accessor<boolean>) {
  const [designs, setDesigns] = createSignal<ReadonlyMap<string, LiveDesignSession>>(new Map());
  /** Which design is open in each channel (by UUID), until the page is closed. */
  const [open, setOpen] = createSignal<ReadonlyMap<string, string>>(new Map());
  /** Types of the designs' files by attachment ID. An attachment never changes. */
  const [files, setFiles] = createSignal<ReadonlyMap<string, DesignFile>>(new Map());
  const asked = new Set<string>();
  let disposed = false;

  function apply(list: readonly LiveDesignSession[]): void {
    if (disposed) return;
    setDesigns((prev) => {
      const accepted = list.filter((d) => d.id && supersedesDesign(d, prev.get(d.id)));
      if (accepted.length === 0) return prev;
      const next = new Map(prev);
      for (const d of accepted) next.set(d.id, d);
      return next;
    });
  }

  async function load(channel: string): Promise<void> {
    if (!channel) return;
    try {
      apply(await client.listLiveDesigns(channel));
    } catch {
      // The next event, channel switch or reconnect brings them.
    }
  }

  /** Gets a design that a message announces and no list had. */
  function ensure(id: string): void {
    if (asked.has(id)) return;
    asked.add(id);
    client.getLiveDesign(id).then(
      (d) => apply([d]),
      () => asked.delete(id),
    );
  }

  const onChanged = (raw: unknown) => apply([(raw as LiveDesignChanged).session]);
  const onReconnect = () => {
    asked.clear();
    void load(activeChannel());
  };
  client.on?.('live_design.changed', onChanged);
  client.on?.('reconnect', onReconnect);
  onCleanup(() => {
    disposed = true;
    client.off?.('live_design.changed', onChanged);
    client.off?.('reconnect', onReconnect);
  });
  createEffect(activeChannel, (channel) => void load(channel));

  const inChannel = createMemo(() => sortDesigns([...designs().values()].filter((d) => d.channel === activeChannel())));
  /** The design in the active channel's pane, or undefined while that is closed. */
  const shown = createMemo(() => inChannel().find((d) => open().get(d.channelId) === d.id));

  function changeOpen(change: (next: Map<string, string>) => void): void {
    setOpen((prev) => {
      const next = new Map(prev);
      change(next);
      return next;
    });
  }

  function rememberFile(attachmentId: string, file: DesignFile): void {
    setFiles((prev) => (prev.has(attachmentId) ? prev : new Map(prev).set(attachmentId, file)));
  }

  return {
    get: (id: string) => designs().get(id),
    inChannel,
    shown,
    connected,
    ensure,
    show: (design: LiveDesignSession) => changeOpen((next) => next.set(design.channelId, design.id)),
    close: (design: LiveDesignSession) => changeOpen((next) => next.delete(design.channelId)),
    fileOf: (design: LiveDesignSession) => files().get(design.attachmentId ?? ''),
    rememberFile,
    /** Tells the owner that a revision can't be shown here. The reader is not told. */
    reportError: (id: string, error: { revision: number; code: string; message?: string }) =>
      void client.reportLiveDesignError(id, error).catch(() => {}),
  };
}

export type LiveDesignStore = ReturnType<typeof createLiveDesignStore>;
