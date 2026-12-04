import { test, expect } from '@playwright/test';
import { desk, owner, signIn, signOut } from './helpers';

// A customer's winter set is kept by the workshop: taken in from the
// customer's page, put on a named shelf, and its tread measured, so that the
// counter knows where the tyres are and whether they will do another winter.

test('a tyre set is taken in, put on a shelf and measured', async ({ page }) => {
  // The owner names a storage place.
  const shelf = 'Hall A · Ställ ' + String(Math.floor(Math.random() * 900 + 100));
  await signIn(page, owner);
  await page.goto('/storage');
  await page.locator('form[action="/storage"] input[name=name]').fill(shelf);
  await page.locator('form[action="/storage"] input[name=capacity]').fill('4');
  await page.getByRole('button', { name: 'Make the place' }).click();
  await expect(page.getByText(shelf).first()).toBeVisible();
  await signOut(page);

  // The front desk takes the set in from the customer's page.
  await signIn(page, desk);
  await page.goto('/customers');
  await page.locator('a[href^="/customers/"]').first().click();
  await page.getByRole('link', { name: 'Tyre sets' }).click();
  const take = page.locator('form[action$="/tyres"]');
  await take.locator('select[name=season]').selectOption('winter_friction');
  await take.locator('input[name=brand]').fill('Nokian');
  await take.locator('input[name=model]').fill('Hakkapeliitta');
  await take.locator('input[name=front]').fill('205/55R16 91T');
  await take.locator('select[name=rims]').selectOption('alloy');
  await take.getByRole('button', { name: 'Take the set in' }).click();
  await expect(page.getByRole('heading', { name: /Nokian Hakkapeliitta/ })).toBeVisible();
  await expect(page.getByText('Not in storage').first()).toBeVisible();

  // It goes on the shelf.
  await page.locator('form[action$="/place"] select[name=place]').selectOption({ label: shelf });
  await page.getByRole('button', { name: 'Save the place' }).click();
  await expect(page.getByText('Stored in ' + shelf)).toBeVisible();

  // One tyre is measured at 2.5 mm: legal, and at the workshop's own limit.
  const tyre = page.locator('ul.lines li', { has: page.locator('form[action$="/tread"]') }).first();
  await tyre.locator('input[name=depth]').fill('2.5');
  await tyre.getByRole('button', { name: 'Record the depth' }).click();
  const measured = page.locator('ul.lines li', { hasText: 'Tread 2.5 mm' }).first();
  await expect(measured).toBeVisible();
  await expect(measured.getByText(/At or below the workshop's limit of/)).toBeVisible();
  await expect(page.getByText('Below the legal minimum of 1.6 mm.')).toHaveCount(0);
});
