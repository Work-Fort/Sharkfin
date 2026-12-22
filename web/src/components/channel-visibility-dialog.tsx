// SPDX-License-Identifier: Apache-2.0
import { ChannelToggleDialog } from './channel-toggle-dialog';

interface ChannelVisibilityDialogProps {
  open: boolean;
  channel: string;
  /** The channel's current visibility; confirming switches to the other one. */
  isPublic: boolean;
  onConfirm: (isPublic: boolean) => Promise<void> | void;
  onClose: () => void;
}

export function ChannelVisibilityDialog(props: ChannelVisibilityDialogProps) {
  return (
    <ChannelToggleDialog
      open={props.open}
      channel={props.channel}
      on={props.isPublic}
      class="sf-visibility-dialog"
      action={(next) => (next ? 'Make public' : 'Make private')}
      description={(next) =>
        next
          ? 'Everyone who can read public channels will see its whole history. Sub-channels keep their own visibility.'
          : 'Only members will be able to read this channel. Sub-channels keep their own visibility.'
      }
      onConfirm={props.onConfirm}
      onClose={props.onClose}
    />
  );
}
