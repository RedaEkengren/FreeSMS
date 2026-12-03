import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';

// A sale from the first terms to the keys: the deal is opened on a car, a
// known defect is stated and accepted, the contract is made, signed and
// completed, the sale is invoiced and paid, and only then is the car handed
// over.

const p = (n: number) => String(n).padStart(2, '0');
const day = (plus: number) => { const d = new Date(Date.now() + plus * 86400000); return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`; };

test('a car is sold: terms, a known defect, contract, invoice, payment and delivery', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }

  const plate = 'AFF' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '64000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption({ index: 1 });
  await page.fill('input[name=purchased_on]', day(0));
  await page.fill('input[name=price]', '100000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();

  // The deal is opened on the car with its terms.
  await page.goto('/cars/deals');
  const open = page.locator('form[action="/cars/deals"]');
  await open.locator('input[name=name]').fill('Karin Köpare');
  await open.locator('input[name=phone]').fill('070-555 01 53');
  await open.locator('select[name=unit]').selectOption({ label: await open.locator('select[name=unit] option', { hasText: plate }).innerText() });
  await open.locator('input[name=price]').fill('129000');
  await open.locator('select[name=tax]').selectOption({ index: 1 });
  await open.locator('input[name=delivery_on]').fill(day(0));
  await open.locator('input[name=delivery_place]').fill('Hos oss');
  await open.locator('input[name=odometer]').fill('64000');
  await open.locator('input[name=payment_terms]').fill('Betalas före leverans');
  await open.getByRole('button', { name: 'Open the deal' }).click();
  await expect(page.getByRole('heading', { name: new RegExp('Deal .*' + plate) })).toBeVisible();

  // A known defect is stated, and the buyer accepts it.
  await page.locator('form[action$="/defects"] textarea[name=description]').fill('Stenskott i vindrutan, ej lagat');
  await page.getByRole('button', { name: 'Add the defect' }).click();
  await page.getByRole('button', { name: 'Accepted, here' }).click();
  await expect(page.getByText('Accepted · In person, here')).toBeVisible();

  // The contract is made from the terms, signed and completed.
  await page.getByRole('button', { name: 'Make the contract' }).click();
  await page.locator('form[action$="/signed"]').getByRole('button', { name: 'Record the signature' }).click();
  await page.getByRole('button', { name: 'Complete the contract' }).click();

  // Invoiced, and the car does not go before the invoice is paid.
  await page.getByRole('button', { name: 'Invoice the sale' }).click();
  await expect(page.getByRole('link', { name: /Invoiced as/ })).toBeVisible();
  const deal = page.url();
  await page.getByRole('button', { name: 'Record the delivery' }).click();
  await expect(page.getByText('The invoice is paid.')).toBeVisible();
  await expect(page.getByText(/Handed over \d/)).toHaveCount(0);
  await page.goto(deal);
  await page.getByRole('link', { name: /Invoiced as/ }).click();
  const pay = page.locator('form[action$="/payments"]');
  await pay.locator('select[name=method]').selectOption('bank');
  await pay.getByRole('button', { name: 'Record the payment' }).click();

  // Paid: the keys are handed over, and the car is delivered.
  await page.goto(deal);
  await page.locator('form[action$="/deliver"] input[name=odometer]').fill('64000');
  await page.getByRole('button', { name: 'Record the delivery' }).click();
  await expect(page.getByText(/Handed over \d/)).toBeVisible();
});
