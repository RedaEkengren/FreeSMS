import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';
import { dealerOn, day } from './dealer';

// How long each car has stood: counted from the day it was bought, even when
// the purchase is typed in months later; the oldest first and marked; the
// list narrowed to an age group; one line among what is waiting for the cars
// past the oldest line; and the lines themselves the shop's own.

async function bought(page: Page, prefix: string, daysAgo: number): Promise<string> {
  const plate = prefix + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '91000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption('private');
  await page.fill('input[name=purchased_on]', day(-daysAgo));
  await page.fill('input[name=price]', '60000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  return plate;
}

test('a car that has stood too long is first on the list and among what is waiting', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  // The shop's lines as they come: 30, 60 and 90 days.
  await page.goto('/cars/stock');
  await page.fill('form[action="/cars/stock/ageing"] input[name=lines]', '30, 60, 90');
  await page.getByRole('button', { name: 'Save the lines' }).click();

  const old = await bought(page, 'OLD', 100);
  const fresh = await bought(page, 'NEW', 0);

  // Typed in today, bought a hundred days ago: a hundred days in stock. The
  // test machine's calendar may be a day off the shop's.
  await page.goto('/cars/stock');
  const oldRow = page.locator('ul.lines li', { hasText: old });
  const freshRow = page.locator('ul.lines li', { hasText: fresh });
  await expect(oldRow).toContainText(/(99|100|101) days in stock/);
  await expect(freshRow).toContainText(/[01] days? in stock/);
  await expect(oldRow.locator('.tag.late')).toBeVisible();
  await expect(freshRow.locator('.tag.late')).toHaveCount(0);
  // Longest in stock first.
  const plates = await page.locator('ul.lines li .row > a').allInnerTexts();
  expect(plates.indexOf(old)).toBeLessThan(plates.indexOf(fresh));

  // Narrowed to the cars past the oldest line.
  await page.locator('form.filters select[name=bucket]').selectOption('90+');
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await expect(oldRow).toBeVisible();
  await expect(freshRow).toHaveCount(0);

  // One line among what is waiting for the owner (the home page shows the
  // first of that list, and this is all of it), leading to the stock list.
  await page.goto('/mine');
  const line = page.getByRole('link', { name: /cars? ha(s|ve) been in stock longer than your oldest age line/ });
  await expect(line).toBeVisible();
  await line.click();
  await expect(page.getByRole('heading', { name: 'Cars in stock' })).toBeVisible();

  // The shop draws its own lines: with the oldest at 120 days the car is
  // in a younger group, unmarked, and nothing is waiting.
  await page.fill('form[action="/cars/stock/ageing"] input[name=lines]', '45, 120');
  await page.getByRole('button', { name: 'Save the lines' }).click();
  await expect(page.locator('form.filters select[name=bucket] option')).toHaveText(['Any age', '0-45 days', '46-120 days', '120+ days']);
  await expect(oldRow.locator('.tag.late')).toHaveCount(0);
  await page.locator('form.filters select[name=bucket]').selectOption('46-120');
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await expect(oldRow).toBeVisible();
  await expect(freshRow).toHaveCount(0);
  await page.goto('/mine');
  await expect(page.getByRole('heading').first()).toBeVisible();
  await expect(page.getByText(/in stock longer than your oldest age line/)).toHaveCount(0);

  // Back to the lines a shop starts with, for whoever comes next.
  await page.goto('/cars/stock');
  await page.fill('form[action="/cars/stock/ageing"] input[name=lines]', '30, 60, 90');
  await page.getByRole('button', { name: 'Save the lines' }).click();
  await expect(oldRow.locator('.tag.late')).toBeVisible();
});
