// Hovering sidebar rows must not shift the layout (#sharkfin#759).
import { test, expect } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { checkSidebarHoverStable, unstarChannel } from './sidebar-metrics';

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function unstarRandom() {
  const { daemonAddr, adminToken } = getConfig();
  await unstarChannel(daemonAddr, adminToken, 'random');
}
test.beforeEach(unstarRandom);
test.afterEach(unstarRandom);

test('hovering sidebar channels and DMs does not shift rows', async ({ page }) => {
  // The admin sees every channel the earlier specs left behind, and each one is hovered.
  test.slow();
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  const sidebar = page.locator('.sf-sidebar');
  await expect(sidebar.locator('void-list-item[selected]').first()).toBeVisible();
  await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
  await checkSidebarHoverStable(page, sidebar, 'random', { expectAddSub: true });
});
