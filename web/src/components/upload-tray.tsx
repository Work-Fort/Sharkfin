// SPDX-License-Identifier: Apache-2.0
import { For, createMemo } from 'solid-js';
import { registerMessages } from '@voidable/ui/messages';
import type { UploadItem } from '../stores/uploads';

// Under a file name Voidable writes "Uploading" while the amount is unknown, which here is only once
// everything is sent and the server is storing the file. A language of our own leaves other apps' words alone.
const LANG = 'en-x-sharkfin';
registerMessages(LANG, { 'fileChip.uploading': 'Finishing…' });

interface UploadTrayProps {
  items: readonly UploadItem[];
  onRemove: (id: string) => void;
  onRetry: (id: string) => void;
}

/** The files that go with the next message. */
export function UploadTray(props: UploadTrayProps) {
  return (
    <void-attachment-tray
      class="sf-upload-tray"
      lang={LANG}
      on:void-remove={(e: CustomEvent<{ value: string }>) => props.onRemove(e.detail.value)}
      on:void-retry={(e: CustomEvent<{ value: string }>) => props.onRetry(e.detail.value)}
    >
      <For each={props.items}>
        {(item) => {
          const progress = createMemo(() => {
            if (item.state() !== 'uploading') return null;
            return item.progress() >= 100 ? '' : item.progress();
          });
          return (
            <void-file-chip
              value={item.id}
              name={item.name}
              bytes={item.file.size}
              type={item.file.type}
              thumbnail={item.previewUrl ?? ''}
              progress={progress()}
              error={item.error() ?? ''}
              removable={!item.sending()}
            />
          );
        }}
      </For>
    </void-attachment-tray>
  );
}
