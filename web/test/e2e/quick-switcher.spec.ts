// The quick switcher keeps the arrow-key selection in view (#sharkfin#886).
import { test, expect } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { checkSwitcherKeepsSelectionInView, seedManyChannels } from './switcher-scroll';

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  cleanup = await seedManyChannels(daemonAddr, adminToken);
});
test.afterAll(() => cleanup?.());

test('arrow keys keep the selected quick switcher row in view', async ({ page }) => {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
  await checkSwitcherKeepsSelectionInView(page);
});
