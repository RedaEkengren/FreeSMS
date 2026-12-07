import { test, expect } from '@playwright/test';
import { desk, owner, signIn, signOut } from './helpers';

// A stored set is booked for its change, and the day fills: the workshop
// says how many sets a day can hold, and the days ahead show how many are
// booked and how many more fit. Runs after 61, which put a set in storage.

// A Friday at least eight days ahead, at ten. Not simply "nine days from
// now": on a Monday that is the Wednesday the planner's spec (13) shuts the
// shop for stocktaking, and the booking is rightly refused.
function aFriday(): string {
  const d = new Date();
  d.setDate(d.getDate() + 8);
  while (d.getDay() !== 5) d.setDate(d.getDate() + 1);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T10:00`;
}

test('a stored set is booked for its change and the day shows what is left', async ({ page }) => {
  // The owner says a day holds three sets.
  await signIn(page, owner);
  await page.goto('/tyres/changes');
  const settings = page.locator('form[action="/tyres/changes/settings"]');
  await settings.locator('input[name=per_day]').fill('3');
  await settings.getByRole('button', { name: 'Save' }).click();
  await expect(page.locator('form[action="/tyres/changes/settings"] input[name=per_day]')).toHaveValue('3');
  await signOut(page);

  // The front desk books the stored set for a day next week.
  await signIn(page, desk);
  await page.goto('/tyres');
  await page.getByRole('link', { name: /Nokian Hakkapeliitta/ }).first().click();
  await expect(page.getByText(/^Stored in /)).toBeVisible();
  const set = page.url();
  await page.locator('form[action$="/book"] input[name=when]').fill(aFriday());
  await page.getByRole('button', { name: 'Book the change' }).click();
  // It is a booking like any other in the workshop's diary.
  await expect(page.getByText('Tyre change', { exact: true }).first()).toBeVisible();
  await page.goto(set);
  await expect(page.getByText(/Booked for a change on /)).toBeVisible();
  await expect(page.locator('form[action$="/book"]')).toHaveCount(0);

  // The day now holds one of its three.
  await page.goto('/tyres/changes');
  await expect(page.locator('ul.lines li', { hasText: '1 booked, 2 free' })).toHaveCount(1);
});
