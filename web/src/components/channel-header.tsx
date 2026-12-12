// SPDX-License-Identifier: Apache-2.0
import { Show, createMemo } from 'solid-js';

interface ChannelHeaderProps {
  name: string;
  topic?: string;
  isPublic?: boolean;
  isDM?: boolean;
  onInvite?: () => void;
  onRename?: () => void;
  can?: (permission: string) => boolean;
}

export function ChannelHeader(props: ChannelHeaderProps) {
  const canInvite = createMemo(() => !props.isPublic && !!props.onInvite && (!props.can || props.can('invite_channel')));
  const canRename = createMemo(() => !props.isDM && !!props.onRename && Boolean(props.can?.('rename_channel')));

  return (
    <>
      <div class="sf-main__header">
        <span class="sf-main__channel-hash">#</span>
        <span class="sf-main__channel-name">{props.name}</span>
        <Show when={props.topic}>
          <span class="sf-main__topic">{props.topic}</span>
        </Show>
        <void-spacer />
        <Show when={canRename()}>
          <void-button size="sm" variant="ghost" on:void-click={() => props.onRename!()}>
            Rename
          </void-button>
        </Show>
        <Show when={canInvite()}>
          <void-button size="sm" variant="outline" on:void-click={() => props.onInvite!()}>
            Invite
          </void-button>
        </Show>
      </div>
      <void-divider />
    </>
  );
}
