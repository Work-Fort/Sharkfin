// The "Channel actions" menu of the channel header.
import { expect, type Page } from '@playwright/test';

export const channelHeader = (page: Page) => page.locator('.sf-main__header').filter({ visible: true });
export const actionsButton = (page: Page) => channelHeader(page).getByRole('button', { name: 'Channel actions', exact: true });
export const actionItems = (page: Page) => channelHeader(page).locator('void-menu-item');

/** Chooses an action by its exact label. */
export async function chooseAction(page: Page, label: string): Promise<void> {
  await actionsButton(page).click();
  await actionItems(page).filter({ hasText: new RegExp(`^\\s*${label}\\s*$`) }).click();
  await expect(actionItems(page)).toHaveCount(0);
}

/** Opens the menu, expects exactly these actions in it, and closes it. Waits for a change made elsewhere to arrive. */
export async function expectActions(page: Page, labels: string[]): Promise<void> {
  await actionsButton(page).click();
  await expect(actionItems(page)).toHaveText(labels);
  await page.keyboard.press('Escape');
  await expect(actionItems(page)).toHaveCount(0);
}

/** Like expectActions, for one action being offered or not. */
export async function expectAction(page: Page, label: string, offered = true): Promise<void> {
  await actionsButton(page).click();
  await expect(actionItems(page).first()).toBeVisible();
  await expect(actionItems(page).filter({ hasText: new RegExp(`^\\s*${label}\\s*$`) })).toHaveCount(offered ? 1 : 0);
  await page.keyboard.press('Escape');
  await expect(actionItems(page)).toHaveCount(0);
}
