// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel } from '@workfort/sharkfin-client';
import { voidEvents } from '../lib/void-events';

interface CreateChannelDialogProps {
  open: boolean;
  parentChannel?: Channel | null;
  onCreate: (name: string, isPublic: boolean, parent?: string) => void;
  onClose: () => void;
}

export function CreateChannelDialog(props: CreateChannelDialogProps) {
  const [name, setName] = createSignal('');
  const [isPublic, setIsPublic] = createSignal(true);

  const parent = createMemo(() => props.parentChannel ?? null);
  const lockedPrivate = createMemo(() => {
    const p = parent();
    return Boolean(p && !p.public);
  });

  // Each time the dialog is open, default visibility to the parent's (or public).
  createEffect(
    () => {
      if (!props.open) return undefined;
      const p = props.parentChannel;
      return p ? p.public : true;
    },
    (initialPublic) => {
      if (initialPublic !== undefined) setIsPublic(initialPublic);
    },
  );

  const slugPreview = createMemo(() => {
    const p = parent();
    const trimmed = name().trim().replace(/^#/, '');
    if (!p || !trimmed) return '';
    const prefix = `${p.name}-`;
    return trimmed.startsWith(prefix) && trimmed.length > prefix.length ? trimmed : `${prefix}${trimmed}`;
  });

  function handleCreate() {
    const n = name().trim();
    if (!n) return;
    const p = parent();
    const publicVal = lockedPrivate() ? false : isPublic();
    if (p) {
      props.onCreate(n, publicVal, p.name);
    } else {
      props.onCreate(n, publicVal);
    }
    setName('');
    setIsPublic(true);
  }

  return (
    <void-dialog size="sm" open={props.open || undefined} ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}>
      <void-dialog-title>
        {parent() ? `New Sub-Channel in #${parent()!.name}` : 'Create Channel'}
      </void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <void-field label={parent() ? 'Sub-channel name' : 'Channel name'}>
            <void-input
              placeholder={parent() ? 'e.g. debug' : 'Channel name'}
              value={name()}
              ref={voidEvents('void-input', { 'void-input': (e) => setName(e.detail.value) })}
              onKeyDown={(e) => {
                if (e.key === 'Enter') handleCreate();
              }}
            />
          </void-field>
          <Show when={slugPreview()}>
            {(slug) => (
              <div class="sf-dialog__hint">
                Canonical channel: <code>#{slug()}</code>
              </div>
            )}
          </Show>
          <void-checkbox
            checked={isPublic() || undefined}
            disabled={lockedPrivate() || undefined}
            ref={voidEvents('void-checkbox', {
              'void-change': (e) => {
                if (!lockedPrivate()) setIsPublic(e.detail.checked);
              },
            })}
          >
            {lockedPrivate() ? 'Private (inherited from parent)' : 'Public channel'}
          </void-checkbox>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button variant="filled" ref={voidEvents('void-button', { 'void-click': handleCreate })}>
          Create
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
