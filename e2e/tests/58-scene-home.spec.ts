import { test, expect } from '@playwright/test';
import { owner, tech, signIn, signOut } from './helpers';
import { dealerOn, day } from './dealer';

// One start page for everybody. The parts the shop runs decide which cards
// can be there, the role decides which may, and what to do comes before how
// the business is doing.

test('the start page shows each role its own cards, and only for the parts the shop runs', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  // A car bought and not yet made ready: something for the dealer to do.
  const plate = 'HEM' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '51000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption('private');
  await page.fill('input[name=purchased_on]', day());
  await page.fill('input[name=price]', '75000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();

  // The owner: what to do, then how the business is doing, money included.
  await page.goto('/');
  const now = page.locator('section.home-now');
  const business = page.locator('section.home-business');
  await expect(now.getByRole('link', { name: /cars? waiting to be made ready/ })).toBeVisible();
  await expect(business.getByText(/Cars in stock, at purchase price/)).toBeVisible();

  // A salesperson: the same thing to do, and nothing about what cars cost.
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
  await page.goto('/');
  await expect(page.locator('section.home-now').getByRole('link', { name: /cars? waiting to be made ready/ })).toBeVisible();
  await expect(page.getByText(/Cars in stock, at purchase price/)).toHaveCount(0);
  await expect(page.getByText(/Work ready to invoice/)).toHaveCount(0);
  await signOut(page);

  // A technician: the workshop's cards only, and no money.
  await signIn(page, tech);
  await page.goto('/');
  await expect(page.getByText(/waiting to be made ready/)).toHaveCount(0);
  await expect(page.locator('section.home-business')).toHaveCount(0);
  await signOut(page);

  // Dealer switched off: its cards are gone from the owner's page, and back
  // when it is switched on again.
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  await dealer.locator('input[name=reason]').fill('Visar startsidan utan bilhandel');
  await dealer.getByRole('button', { name: 'Switch off' }).click();
  // With cars in stock it first shows what is open and asks again.
  await expect(page.getByText('Switched off, these stay as they are, and nobody can carry on with them until it is switched on again.')).toBeVisible();
  await dealer.locator('input[name=confirm]').check();
  await dealer.getByRole('button', { name: 'Switch off' }).click();
  await page.goto('/');
  await expect(page.getByText(/waiting to be made ready/)).toHaveCount(0);
  await expect(page.getByText(/Cars in stock, at purchase price/)).toHaveCount(0);
  await dealerOn(page);
  await page.goto('/');
  await expect(page.locator('section.home-now').getByRole('link', { name: /cars? waiting to be made ready/ })).toBeVisible();
});
