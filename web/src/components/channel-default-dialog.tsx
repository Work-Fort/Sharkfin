// SPDX-License-Identifier: Apache-2.0
import { ChannelToggleDialog } from './channel-toggle-dialog';

interface ChannelDefaultDialogProps {
  open: boolean;
  channel: string;
  /** Whether new users join the channel now; confirming switches to the other value. */
  isDefault: boolean;
  onConfirm: (isDefault: boolean) => Promise<void> | void;
  onClose: () => void;
}

export function ChannelDefaultDialog(props: ChannelDefaultDialogProps) {
  return (
    <ChannelToggleDialog
      open={props.open}
      channel={props.channel}
      on={props.isDefault}
      class="sf-default-dialog"
      action={(next) => (next ? 'Make default' : 'Remove default')}
      description={(next) =>
        next
          ? 'New users and agents will join this channel when they first connect. Nobody already here is added.'
          : 'New users and agents will no longer join this channel by themselves. Current members stay.'
      }
      onConfirm={props.onConfirm}
      onClose={props.onClose}
    />
  );
}
