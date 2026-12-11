// SPDX-License-Identifier: Apache-2.0
import { usePermissions } from '../lib/hooks';

export function createPermissionStore() {
  const { can, update, permissions } = usePermissions();
  return { can, permissions, update };
}
