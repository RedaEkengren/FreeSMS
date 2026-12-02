import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// A fleet car's service falls due and the rental calendar sets time aside for
// it before the date: the owner gives the unit a service plan and says when it
// was last done, and the service page offers to set time aside and then lets
// the desk confirm it.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}


test('a service that falls due gets time set aside in the rental calendar', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/rental');
  await page.locator('a[href^="/rental/units/"]').first().click();
  await open(page);

  const plan = page.locator('form[action$="/service-plan"]');
  await plan.locator('input[name=months]').fill('12');
  await plan.locator('input[name=hours]').fill('4');
  await plan.getByRole('button', { name: 'Save the plan' }).click();

  await open(page);
  // Last done a year ago less a week: due in about a week.
  const done = page.locator('form[action$="/service-done"]');
  const lastYear = new Date();
  lastYear.setFullYear(lastYear.getFullYear() - 1);
  lastYear.setDate(lastYear.getDate() + 7);
  const p = (n: number) => String(n).padStart(2, '0');
  await done.locator('input[name=done_on]').fill(`${lastYear.getFullYear()}-${p(lastYear.getMonth() + 1)}-${p(lastYear.getDate())}`);
  await done.getByRole('button', { name: 'Record it' }).click();

  // Falling due, with nothing set aside; one click sets time aside and the
  // desk can confirm it.
  await page.goto('/rental/service');
  await expect(page.getByRole('button', { name: 'Set time aside' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Confirm the time' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Set time aside' }).click();
  await expect(page.getByRole('button', { name: 'Confirm the time' })).toBeVisible();
});
