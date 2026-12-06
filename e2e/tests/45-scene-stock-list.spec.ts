import { test, expect } from '@playwright/test';
import { owner, signIn, signOut, shopClock } from './helpers';

// A car bought for resale lands on the stock list with its days in stock, and
// the owner, who may see what cars cost, reads the stock value above the list,
// and a salesperson reads the same list with nothing about what it cost.

test('a car bought for resale is on the stock list with its days and value', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }

  const plate = 'LAG' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '123456');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption({ index: 1 });
  // Bought today, by the shop's calendar and not this machine's: just after
  // midnight in Stockholm a runner on UTC is still on yesterday, and the car
  // would have been a day in stock already.
  await page.fill('input[name=purchased_on]', (await shopClock(page, 0)).slice(0, 10));
  await page.fill('input[name=price]', '85000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();

  await page.goto('/cars/stock');
  await expect(page.getByRole('heading', { name: 'Cars in stock' })).toBeVisible();
  const row = page.locator('ul.lines li', { hasText: plate });
  await expect(row).toBeVisible();
  await expect(row.getByText('0 days in stock')).toBeVisible();
  await expect(page.getByText(/Stock value/)).toBeVisible();

  // A salesperson, added by the owner, sees the car and no figures.
  const sales = { name: 'Sara Säljare', email: 'sales@e2e.test', password: 'säljarens lösenfras 1' };
  await page.goto('/staff');
  const add = page.locator('form[action="/staff"]');
  await add.locator('input[name=name]').fill(sales.name);
  await add.locator('input[name=email]').fill(sales.email);
  await add.locator('select[name=role]').selectOption('sales');
  await add.locator('input[name=password]').fill(sales.password);
  await page.getByRole('button', { name: 'Add them' }).click();
  await expect(page.getByText(sales.name)).toBeVisible();
  await signOut(page);
  await signIn(page, sales);
  await page.goto('/cars/stock');
  await expect(page.locator('ul.lines li', { hasText: plate })).toBeVisible();
  await expect(page.getByText(/Stock value/)).toHaveCount(0);
  expect(await page.content()).not.toMatch(/85[\s\u00a0]?000/);
});
