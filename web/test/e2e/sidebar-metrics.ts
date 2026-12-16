// Shared sidebar hover-stability checks (#sharkfin#759): revealing a row's
// hover actions (star, "+ sub-channel") must not move or resize any row, nor
// shift a row's name or badges sideways.
import { expect, type Locator, type Page } from '@playwright/test';

export interface RowBox {
  label: string;
  y: number;
  height: number;
  nameX: number | null;
  badgeX: number | null;
  selected: boolean;
}

const ROWS = '.sf-channel-item, .sf-dm-item';

/**
 * `y` is relative to the scrolled content: Playwright scrolls the sidebar to reach a row
 * once the list no longer fits, and that moves every row on screen without any shift.
 */
export async function measureRows(scope: Locator): Promise<RowBox[]> {
  return scope.locator(ROWS).evaluateAll((rows) =>
    rows
      .filter((r) => (r as HTMLElement).offsetParent !== null)
      .map((r) => {
        const box = r.getBoundingClientRect();
        let scrolled = 0;
        // Through slots and shadow roots too: the scrolling element can be inside a component.
        for (let n: Node | null = r; n; n = (n as Element).assignedSlot ?? n.parentNode ?? (n as ShadowRoot).host ?? null) {
          scrolled += (n as Element).scrollTop ?? 0;
        }
        const name = r.querySelector('.sf-channel__name, .sf-dm__name');
        const badge = r.querySelector('void-badge');
        return {
          label: r.getAttribute('data-channel') ?? r.textContent?.trim() ?? '',
          y: box.y + scrolled,
          height: box.height,
          nameX: name ? name.getBoundingClientRect().x : null,
          badgeX: badge ? badge.getBoundingClientRect().x : null,
          selected: r.hasAttribute('selected'),
        };
      }),
  );
}

export function expectSameBoxes(actual: RowBox[], rest: RowBox[], context: string) {
  expect(actual.map((r) => r.label), context).toEqual(rest.map((r) => r.label));
  actual.forEach((row, i) => {
    const base = rest[i];
    const where = `${context}: row ${row.label}`;
    expect(Math.abs(row.y - base.y), `${where} y`).toBeLessThan(0.5);
    expect(Math.abs(row.height - base.height), `${where} height`).toBeLessThan(0.5);
    if (base.nameX !== null) expect(Math.abs(row.nameX! - base.nameX), `${where} name x`).toBeLessThan(0.5);
    if (base.badgeX !== null) expect(Math.abs(row.badgeX! - base.badgeX), `${where} badge x`).toBeLessThan(0.5);
  });
}

/** Moves the pointer off the sidebar and waits a frame so :hover styles clear. */
export async function rest(page: Page) {
  await page.mouse.move(0, 0);
  await page.mouse.move(page.viewportSize()!.width - 1, page.viewportSize()!.height - 1);
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
}

/** Hovers every visible row in turn and asserts no row moves, resizes or shifts. */
export async function sweepHover(page: Page, scope: Locator, context: string) {
  await rest(page);
  const baseline = await measureRows(scope);
  expect(baseline.length, `${context}: rows to sweep`).toBeGreaterThan(0);
  const rows = scope.locator(ROWS).filter({ visible: true });
  for (let i = 0; i < baseline.length; i++) {
    await rows.nth(i).hover();
    expectSameBoxes(await measureRows(scope), baseline, `${context} hovering ${baseline[i].label}`);
  }
  await rest(page);
  return baseline;
}

/**
 * Full channel + DM check. Stars `starChannel` by clicking (then unstars it
 * again), so the sweep covers starred, unstarred, parent ("+" when the user
 * may create channels) and selected rows.
 */
export async function checkSidebarHoverStable(
  page: Page,
  sidebar: Locator,
  starChannel: string,
  { expectAddSub }: { expectAddSub: boolean },
) {
  // Only visible rows: the sidebar can keep a hidden copy of the list mounted.
  const channelRows = sidebar.locator('.sf-channel-item').filter({ visible: true });
  const target = sidebar.locator(`.sf-channel-item[data-channel="${starChannel}"]`).filter({ visible: true });
  await expect(target).toHaveCount(1);
  await rest(page);
  const before = await measureRows(sidebar);
  const unstarredHeight = before.find((r) => r.label === starChannel)!.height;

  const star = target.locator('.sf-channel__star');
  await target.hover();
  await star.click();
  await expect(star).toHaveClass(/sf-star--on/);
  try {
    await rest(page);
    // Starring may re-rank rows, so measure the starred row by label.
    const starred = (await measureRows(sidebar)).find((r) => r.label === starChannel)!;
    expect(Math.abs(starred.height - unstarredHeight), 'starred row height').toBeLessThan(0.5);
    await expect(star).toBeVisible();

    // Channels: starred, unstarred, parent with "+", selected.
    // "+ sub-channel" only renders for users allowed to create channels.
    if (expectAddSub) await expect(channelRows.locator('.sf-channel__add-sub').first()).toBeAttached();
    const baseline = await sweepHover(page, sidebar, 'channels');
    const selected = baseline.filter((r) => r.selected);
    expect(selected.length, 'one selected channel').toBe(1);
    for (const row of baseline.filter((r) => !r.selected)) {
      expect(Math.abs(row.height - selected[0].height), `selected vs ${row.label} height`).toBeLessThan(0.5);
    }
  } finally {
    await target.hover();
    await star.click();
  }
  await expect(star).not.toHaveClass(/sf-star--on/);
  // A mouse click must not leave the action pinned once the pointer leaves.
  await rest(page);
  await expect(star).toHaveCSS('visibility', 'hidden');
  const after = (await measureRows(sidebar)).find((r) => r.label === starChannel)!;
  expect(Math.abs(after.height - unstarredHeight), 'row height after click + leave').toBeLessThan(0.5);

  // DMs.
  await sidebar.getByText('DMs', { exact: true }).filter({ visible: true }).first().click();
  await expect(sidebar.locator('.sf-dm-item').filter({ visible: true }).first()).toBeVisible();
  await sweepHover(page, sidebar, 'DMs');
  await sidebar.getByText('Channels', { exact: true }).filter({ visible: true }).first().click();
}
