// SPDX-License-Identifier: Apache-2.0
import type { User } from '@workfort/sharkfin-client';
import { UserPickerDialog } from './user-picker-dialog';

interface DMDialogProps {
  users: User[];
  currentUsername: string;
  open: boolean;
  onSelect: (username: string) => void;
  onClose: () => void;
}

export function DMDialog(props: DMDialogProps) {
  return (
    <UserPickerDialog
      title="New Direct Message"
      users={props.users}
      open={props.open}
      exclude={props.currentUsername}
      onSelect={props.onSelect}
      onClose={props.onClose}
    />
  );
}
