import { test, expect, Page } from '@playwright/test';
import { owner, desk, signIn, signOut, pricedJob } from './helpers';

// The workshop's inspections follow its own checklists, written in its own
// words. A checklist changed afterwards changes the next inspection, not one
// already made; one retired is not offered again, and its inspections stay.

const n = String(Math.floor(Math.random() * 900 + 100));
const name = 'Höstkoll ' + n;

const points = (page: Page) => page.locator('main .card > .row > strong');

async function start(page: Page, plate: string): Promise<string> {
  await pricedJob(page, plate);
  await page.locator('form[action$="/inspect"] select[name=template_id]').selectOption({ label: name });
  await page.locator('form[action$="/inspect"]').getByRole('button', { name: 'Start it' }).click();
  await expect(page).toHaveURL(/\/inspections\/[0-9a-f-]{36}$/);
  return page.url();
}

test('an inspection follows the checklist the workshop wrote, and keeps the one it was made with', async ({ page }) => {
  test.setTimeout(60_000);
  // The owner writes the checklist, a line for each thing to look at.
  await signIn(page, owner);
  await page.goto('/checklists');
  await page.fill('input[name=name]', name);
  await page.fill('textarea[name=checkpoints]', 'Bromsar fram\nTorkarblad\nBatteriets poler');
  await page.getByRole('button', { name: 'Make the checklist' }).click();
  const listed = page.locator('ul.lines > li', { hasText: name });
  await expect(listed).toContainText('3 checkpoints');
  await signOut(page);

  // The front desk starts an inspection from it: the three lines, as written,
  // none of them looked at yet.
  await signIn(page, desk);
  const first = await start(page, 'CHK' + n);
  await expect(points(page)).toHaveText(['Bromsar fram', 'Torkarblad', 'Batteriets poler']);
  await expect(page.getByText('not checked')).toHaveCount(3);
  const blades = page.locator('.card', { hasText: 'Torkarblad' });
  await blades.locator('input[name=note]').fill('Spruckna, byts');
  await blades.getByRole('button', { name: 'Fail' }).click();
  await expect(page.locator('.card', { hasText: 'Torkarblad' }).locator('.tag.late')).toHaveText('fail');
  await signOut(page);

  // The owner changes the checklist: one line reworded, one added. The page
  // says inspections already made keep theirs.
  await signIn(page, owner);
  await page.goto('/checklists');
  await listed.getByRole('link', { name }).click();
  await expect(page.getByText('Used in 1 inspection. Those keep the list they were made with.')).toBeVisible();
  await page.fill('textarea[name=checkpoints]', 'Bromsar fram och bak\nTorkarblad\nBatteriets poler\nSpolarvätska');
  await page.getByRole('button', { name: 'Save the checklist' }).click();
  await expect(listed).toContainText('4 checkpoints');
  await expect(listed).toContainText('used 1 time');
  await signOut(page);

  // The inspection already made is as it was, the answer with it.
  await signIn(page, desk);
  await page.goto(first);
  await expect(points(page)).toHaveText(['Bromsar fram', 'Torkarblad', 'Batteriets poler']);
  await expect(page.locator('.card', { hasText: 'Torkarblad' })).toContainText('Spruckna, byts');
  // The next one follows the checklist as it is now.
  await start(page, 'CHL' + n);
  await expect(points(page)).toHaveText(['Bromsar fram och bak', 'Torkarblad', 'Batteriets poler', 'Spolarvätska']);
  await signOut(page);

  // Retired, it is not offered for a new inspection, and is still there to
  // be used again.
  await signIn(page, owner);
  await page.goto('/checklists');
  await listed.getByRole('button', { name: 'Retire it' }).click();
  await expect(listed.locator('.tag', { hasText: 'retired' })).toBeVisible();
  await expect(listed.getByRole('button', { name: 'Use it again' })).toBeVisible();
  await pricedJob(page, 'CHM' + n);
  await expect(page.locator('form[action$="/inspect"] select[name=template_id] option', { hasText: name })).toHaveCount(0);
  // What was inspected with it stays readable.
  await page.goto(first);
  await expect(points(page)).toHaveText(['Bromsar fram', 'Torkarblad', 'Batteriets poler']);
});
