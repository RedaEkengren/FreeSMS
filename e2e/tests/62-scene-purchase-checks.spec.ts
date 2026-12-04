import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { carForSale, chooseCar, dealerOn, day } from './dealer';

// No money leaves for a car before it has been checked. A trade-in handed
// over is in stock at once, but its credit is held until every check the
// shop requires has passed -- or the owner lets it through and says why.

test('a trade-in is credited only once its checks have passed', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'KTR', '90000');
  const old = 'INB' + String(Math.floor(Math.random() * 900 + 100));

  // A deal with a trade-in, contracted.
  await page.goto('/cars/deals');
  const open = 'form[action="/cars/deals"]';
  await page.fill(`${open} input[name=name]`, 'Bodil Bytare');
  await page.fill(`${open} input[name=phone]`, '070-555 01 62');
  await chooseCar(page, open, plate);
  await page.locator(`${open} select[name=buyer_kind]`).selectOption('consumer');
  await page.fill(`${open} input[name=price]`, '140000');
  await page.locator(`${open} select[name=tax]`).selectOption('ordinary');
  await page.locator(`${open} input[name=ti_reg]`).first().fill(old);
  await page.locator(`${open} input[name=ti_km]`).first().fill('150000');
  await page.locator(`${open} input[name=ti_credit]`).first().fill('30000');
  await page.locator(`${open} select[name=ti_seller_type]`).first().selectOption('private');
  await page.getByRole('button', { name: 'Open the deal' }).click();
  await expect(page.getByRole('heading', { name: new RegExp('Deal .*' + plate) })).toBeVisible();
  const deal = page.url();
  await page.getByRole('button', { name: 'Make the contract' }).click();
  await page.locator('form[action$="/signed"]').getByRole('button', { name: 'Record the signature' }).click();
  await page.getByRole('button', { name: 'Complete the contract' }).click();

  // Handed over: in stock, and its credit held.
  await page.goto('/cars/stock');
  const waiting = () => page.locator('section', { has: page.getByRole('heading', { name: 'Trade-ins to take in' }) }).locator('li', { hasText: old });
  await waiting().locator('input[name=received_on]').fill(day());
  await waiting().getByRole('button', { name: 'Record it received' }).click();
  await page.goto('/cars/stock');
  await expect(waiting().getByText('Received, not credited')).toBeVisible();

  // Crediting it now is refused: the checks have not passed.
  await waiting().getByRole('button', { name: 'Credit it now its checks have passed' }).click();
  await expect(page.getByRole('alert')).toContainText("The trade-in's checks before money leaves have not all passed");

  // Each check the shop requires is recorded as passed on the car.
  await page.goto('/cars/stock');
  await page.locator('ul.lines li a', { hasText: old }).first().click();
  await expect(page.getByText('Still to pass:')).toBeVisible();
  const kinds = await page.locator('form[action$="/checks"] select[name=kind] option').evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value));
  for (const kind of kinds) {
    if (!(await page.getByText('Still to pass:').count())) break;
    await page.locator('form[action$="/checks"] select[name=kind]').selectOption(kind);
    await page.locator('form[action$="/checks"] select[name=result]').selectOption('pass');
    await page.getByRole('button', { name: 'Record the check' }).click();
  }
  await expect(page.getByText('Every check required has passed.')).toBeVisible();

  // Now it is credited, and the deal says so.
  await page.goto('/cars/stock');
  await waiting().getByRole('button', { name: 'Credit it now its checks have passed' }).click();
  await page.goto(deal);
  await expect(page.locator('ul.lines li', { hasText: 'Trade-in: ' + old })).toContainText('Credited');
  await expect(page.locator('ul.lines li', { hasText: 'Trade-in: ' + old })).not.toContainText('not credited');
});
