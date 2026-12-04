import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { dealerOn, day } from './dealer';

// A car sold on somebody else's behalf is in stock without being the
// dealer's: it has an agreement instead of a purchase, with the lowest
// price, the commission and how long it runs. If the owner takes it back,
// the agreement ends with a reason and the car leaves stock without a sale.

test('a car on consignment is in stock under its agreement, and leaves when the owner takes it back', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  const plate = 'KOM' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/consign');
  const form = page.locator('form[action="/cars/consign"]');
  await form.locator('input[name=registration]').fill(plate);
  await form.locator('input[name=make]').fill('Saab');
  await form.locator('input[name=model_name]').fill('9-5');
  await form.locator('input[name=principal_name]').fill('Ulla Uppdragsgivare');
  await form.locator('input[name=principal_phone]').fill('070-555 01 65');
  await form.locator('select[name=seller_type]').selectOption('private');
  await form.locator('input[name=minimum]').fill('80000');
  await form.locator('input[name=commission_share]').fill('10');
  await form.locator('input[name=starts_on]').fill(day());
  await form.locator('input[name=ends_on]').fill(day(60));
  await form.getByRole('button', { name: 'Take the car in' }).click();

  // In stock, under its agreement and not as a purchase.
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  await expect(page.getByRole('heading', { name: 'On consignment for Ulla Uppdragsgivare' })).toBeVisible();
  await expect(page.getByText(/Lowest price SEK\s80,000\.00/)).toBeVisible();
  await expect(page.getByRole('heading', { name: 'The purchase' })).toHaveCount(0);

  // The owner takes it back: the agreement ends, with the reason.
  const end = page.locator('form[action$="/end"]:has(select[name=how])');
  await end.locator('select[name=how]').selectOption('withdrawn');
  await end.locator('input[name=consign_reason]').fill('Ägaren säljer den själv');
  await end.getByRole('button', { name: 'End the consignment' }).click();
  await expect(page.locator('p.waiting .tag', { hasText: 'Closed without a sale' })).toBeVisible();
});
