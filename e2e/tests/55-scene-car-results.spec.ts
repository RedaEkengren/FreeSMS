import { test, expect } from '@playwright/test';
import { owner, signIn, signOut } from './helpers';
import { carForSale, dealerOn, soldAndDelivered } from './dealer';

// What a sold car earned is its price less what it was bought for and every
// cost put on it. The owner reads it car by car; a salesperson may not.

test('what a sold car earned counts its costs, and a salesperson may not read it', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'RSL', '100000');

  // A cost on the car, before it is sold.
  const cost = page.locator('form[action$="/costs"]');
  await cost.locator('input[name=net]').fill('4000');
  await cost.locator('input[name=rate]').fill('0');
  await cost.getByRole('button', { name: 'Record the cost' }).click();

  await soldAndDelivered(page, plate, 'Karin Köpare', '150000');

  await page.goto('/cars/results');
  const row = page.locator('ul.lines li', { hasText: plate });
  await expect(row).toBeVisible();
  await expect(row.locator('strong')).toContainText(/SEK\s16,000\.00/);

  // A salesperson sells cars and does not see what they earned.
  const sales = { name: 'Sara Säljare', email: 'sales@e2e.test', password: 'säljarens lösenfras 1' };
  await page.goto('/staff');
  if (!(await page.getByText(sales.name).count())) {
    const add = page.locator('form[action="/staff"]');
    await add.locator('input[name=name]').fill(sales.name);
    await add.locator('input[name=email]').fill(sales.email);
    await add.locator('select[name=role]').selectOption('sales');
    await add.locator('input[name=password]').fill(sales.password);
    await page.getByRole('button', { name: 'Add them' }).click();
  }
  await signOut(page);
  await signIn(page, sales);
  const res = await page.goto('/cars/results');
  expect(res?.status()).not.toBe(200);
  expect(await page.content()).not.toContain(plate);
});
