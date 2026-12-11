// SPDX-License-Identifier: Apache-2.0
import type { User } from '@workfort/sharkfin-client';
import { UserPickerDialog } from './user-picker-dialog';

interface InviteDialogProps {
  channel: string;
  users: User[];
  open: boolean;
  onInvite: (channel: string, username: string) => void;
  onClose: () => void;
}

export function InviteDialog(props: InviteDialogProps) {
  return (
    <UserPickerDialog
      title={`Invite to #${props.channel}`}
      users={props.users}
      open={props.open}
      onSelect={(username) => props.onInvite(props.channel, username)}
      onClose={props.onClose}
    />
  );
}
