// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type { Handle, SharkfinClient } from '@workfort/sharkfin-client';

export function createHandleStore(client: SharkfinClient) {
  const [handles, setHandles] = createSignal<Handle[]>([]);

  function refresh(): Promise<void> {
    const fn = (client as { listHandles?: () => Promise<Handle[]> }).listHandles;
    if (!fn) return Promise.resolve();
    return fn
      .call(client)
      .then((list) => {
        setHandles(list);
      })
      .catch(() => {});
  }

  void refresh();

  const onChanged = () => {
    void refresh();
  };
  client.on?.('handle.changed', onChanged);
  onCleanup(() => client.off?.('handle.changed', onChanged));

  return { handles, setHandles, refresh };
}
