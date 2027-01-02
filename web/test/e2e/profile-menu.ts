// The menu of the signed-in person at the top of the sidebar.
import type { Locator, Page } from '@playwright/test';

export const profileMenuButton = (root: Page | Locator): Locator =>
  root.getByRole('button', { name: 'Your menu', exact: true }).filter({ visible: true });

export async function chooseFromProfileMenu(root: Page | Locator, item: string | RegExp): Promise<void> {
  await profileMenuButton(root).click();
  await root.getByRole('menuitem', { name: item }).filter({ visible: true }).click();
}

export const openSettings = (root: Page | Locator): Promise<void> => chooseFromProfileMenu(root, 'Settings');
