import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { carForSale, chooseCar, dealerOn, day } from './dealer';

// A buyer trades their own car in. It is a purchase of its own, settled
// against the sale: the car sold keeps its full price, the trade-in comes
// into stock as a car of its own, and it is credited only once it has been
// handed over.

test('a trade-in is a purchase of its own, settled against the sale', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'NYA', '100000');
  const old = 'GML' + String(Math.floor(Math.random() * 900 + 100));

  await page.goto('/cars/deals');
  const open = 'form[action="/cars/deals"]';
  await page.fill(`${open} input[name=name]`, 'Bodil Bytare');
  await page.fill(`${open} input[name=phone]`, '070-555 01 57');
  await chooseCar(page, open, plate);
  await page.locator(`${open} select[name=buyer_kind]`).selectOption('consumer');
  await page.fill(`${open} input[name=price]`, '150000');
  await page.locator(`${open} select[name=tax]`).selectOption('ordinary');
  await page.locator(`${open} input[name=ti_reg]`).first().fill(old);
  await page.locator(`${open} input[name=ti_make]`).first().fill('Volvo');
  await page.locator(`${open} input[name=ti_model]`).first().fill('V70');
  await page.locator(`${open} input[name=ti_km]`).first().fill('181000');
  await page.locator(`${open} input[name=ti_credit]`).first().fill('40000');
  await page.locator(`${open} select[name=ti_seller_type]`).first().selectOption('private');
  await page.getByRole('button', { name: 'Open the deal' }).click();
  await expect(page.getByRole('heading', { name: new RegExp('Deal .*' + plate) })).toBeVisible();

  // The car sold keeps its full price; the trade-in is set against it.
  await expect(page.locator('ul.lines li', { hasText: 'Price of the car' })).toContainText(/SEK\s150,000\.00/);
  await expect(page.locator('ul.lines li', { hasText: 'To pay in all' })).toContainText(/SEK\s150,000\.00/);
  const tradeIn = page.locator('ul.lines li', { hasText: 'Trade-in: ' + old });
  await expect(tradeIn).toContainText(/40,000\.00/);
  await expect(tradeIn).toContainText('Not yet received');
  await expect(page.locator('ul.lines li', { hasText: 'Left to pay after the trade-in' })).toContainText(/SEK\s110,000\.00/);
  const deal = page.url();

  // The contract is made with the trade-in in it, signed and completed.
  await page.getByRole('button', { name: 'Make the contract' }).click();
  await page.locator('form[action$="/signed"]').getByRole('button', { name: 'Record the signature' }).click();
  await page.getByRole('button', { name: 'Complete the contract' }).click();

  // It waits on the stock page until the car is handed over.
  await page.goto('/cars/stock');
  const waiting = page.locator('section', { has: page.getByRole('heading', { name: 'Trade-ins to take in' }) }).locator('li', { hasText: old });
  await expect(waiting.getByText('Not yet received')).toBeVisible();
  await waiting.locator('input[name=received_on]').fill(day());
  await waiting.getByRole('button', { name: 'Record it received' }).click();

  // Received: it is a car in stock of its own.
  await page.goto('/cars/stock');
  await expect(page.locator('ul.lines li a', { hasText: old }).first()).toBeVisible();
  await page.goto(deal);
  await expect(page.locator('ul.lines li', { hasText: 'Trade-in: ' + old })).toContainText('Received, not credited');
});
