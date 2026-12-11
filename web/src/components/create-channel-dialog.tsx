// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';

interface CreateChannelDialogProps {
  open: boolean;
  onCreate: (name: string, isPublic: boolean) => void;
  onClose: () => void;
}

export function CreateChannelDialog(props: CreateChannelDialogProps) {
  const [name, setName] = createSignal('');
  const [isPublic, setIsPublic] = createSignal(true);

  function handleCreate() {
    const n = name().trim();
    if (!n) return;
    props.onCreate(n, isPublic());
    setName('');
    setIsPublic(true);
  }

  return (
    <void-dialog size="sm" open={props.open || undefined} on:void-close={props.onClose}>
      <void-dialog-title>Create Channel</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <void-field label="Channel name">
            <void-input
              placeholder="Channel name"
              value={name()}
              on:void-input={(e: CustomEvent<{ value: string }>) => setName(e.detail.value)}
              on:keydown={(e: KeyboardEvent) => {
                if (e.key === 'Enter') handleCreate();
              }}
            />
          </void-field>
          <void-checkbox
            checked={isPublic() || undefined}
            on:void-change={(e: CustomEvent<{ checked: boolean }>) => setIsPublic(e.detail.checked)}
          >
            Public channel
          </void-checkbox>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" on:void-click={props.onClose}>Cancel</void-button>
        <void-button variant="filled" on:void-click={handleCreate}>Create</void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
