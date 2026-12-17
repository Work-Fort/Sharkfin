// SPDX-License-Identifier: Apache-2.0
import { For, createMemo } from 'solid-js';
import type { UploadItem } from '../stores/uploads';
import { voidEvents } from '../lib/void-events';

// The amount is unknown only once everything is sent and the server is storing the file. A Voidable
// without progress-text (an older Scope) says "Uploading" instead.
const STORING_TEXT = 'Finishing…';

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
      ref={voidEvents('void-attachment-tray', {
        'void-remove': (e) => props.onRemove(e.detail.value),
        'void-retry': (e) => props.onRetry(e.detail.value),
      })}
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
              progress-text={progress() === '' ? STORING_TEXT : ''}
              error={item.error() ?? ''}
              removable={!item.sending()}
            />
          );
        }}
      </For>
    </void-attachment-tray>
  );
}
