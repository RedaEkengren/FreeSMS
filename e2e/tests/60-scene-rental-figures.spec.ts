import { test, expect } from '@playwright/test';
import { owner, tech, signIn, signOut } from './helpers';

// What each unit earned, by month: the rent on its invoices before VAT, by
// unit and by category, for whoever runs the shop. Runs after 59, which
// rented the trailer S1 out and invoiced it.

test('the rental figures show what each unit earned, to whoever runs the shop', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/rental/figures');
  await expect(page.getByRole('heading', { name: 'Rental figures' })).toBeVisible();

  // The trailer: 1 000 kronor invoiced with VAT is 800 of revenue.
  const unit = page.locator('tbody tr', { has: page.locator('th', { hasText: /^S1$/ }) });
  await expect(unit).toContainText(/SEK\s800\.00/);
  // And the same on its category's row.
  const category = page.locator('tbody tr', { has: page.locator('th', { hasText: /^Släp$/ }) });
  await expect(category).toContainText(/SEK\s800\.00/);
  // What is not rental revenue is said on the page.
  await expect(page.getByText(/damage compensation and deposits are not rental revenue/)).toBeVisible();
  await signOut(page);

  // A technician has no such page.
  await signIn(page, tech);
  const res = await page.goto('/rental/figures');
  expect(res?.status()).not.toBe(200);
  expect(await page.content()).not.toMatch(/SEK\s800\.00/);
});
