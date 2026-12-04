import { expect, Page } from '@playwright/test';

// What the dealer scenes share: switching the module on, buying a car for
// resale and putting it up for sale, and selling one all the way to the keys.
// Everything through the forms, as the owner.

const p = (n: number) => String(n).padStart(2, '0');
export const day = (plus = 0) => {
  const d = new Date(Date.now() + plus * 86400000);
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
};

export async function dealerOn(page: Page) {
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }
}

// A car bought from a private seller and put up for sale; returns its
// registration and leaves the page on the car.
export async function carForSale(page: Page, prefix: string, price: string): Promise<string> {
  const plate = prefix + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '64000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption('private');
  await page.fill('input[name=purchased_on]', day());
  await page.fill('input[name=price]', price);
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();
  await expect(page.locator('p.waiting .tag', { hasText: 'For sale' })).toBeVisible();
  return plate;
}

// Chooses the car with that registration in a form's car list.
export async function chooseCar(page: Page, form: string, plate: string) {
  const option = page.locator(`${form} select[name=unit] option`, { hasText: plate });
  await page.locator(`${form} select[name=unit]`).selectOption(await option.getAttribute('value') ?? '');
}

// A car sold to a consumer and handed over: deal, contract signed and
// completed, invoiced, paid by bank, delivered. Returns the deal's URL.
export async function soldAndDelivered(page: Page, plate: string, buyer: string, price: string): Promise<string> {
  await page.goto('/cars/deals');
  const open = 'form[action="/cars/deals"]';
  await page.fill(`${open} input[name=name]`, buyer);
  await page.fill(`${open} input[name=phone]`, '070-555 01 60');
  await chooseCar(page, open, plate);
  await page.locator(`${open} select[name=buyer_kind]`).selectOption('consumer');
  await page.fill(`${open} input[name=price]`, price);
  await page.locator(`${open} select[name=tax]`).selectOption('ordinary');
  await page.fill(`${open} input[name=delivery_on]`, day());
  await page.fill(`${open} input[name=delivery_place]`, 'Hos oss');
  await page.fill(`${open} input[name=odometer]`, '64000');
  await page.fill(`${open} input[name=payment_terms]`, 'Betalas före leverans');
  await page.getByRole('button', { name: 'Open the deal' }).click();
  await expect(page.getByRole('heading', { name: new RegExp('Deal .*' + plate) })).toBeVisible();
  const deal = page.url();
  await page.getByRole('button', { name: 'Make the contract' }).click();
  await page.locator('form[action$="/signed"]').getByRole('button', { name: 'Record the signature' }).click();
  await page.getByRole('button', { name: 'Complete the contract' }).click();
  await page.getByRole('button', { name: 'Invoice the sale' }).click();
  await page.getByRole('link', { name: /Invoiced as/ }).click();
  const pay = page.locator('form[action$="/payments"]');
  await pay.locator('select[name=method]').selectOption('bank');
  await pay.getByRole('button', { name: 'Record the payment' }).click();
  await page.goto(deal);
  await page.locator('form[action$="/deliver"] input[name=odometer]').fill('64000');
  await page.getByRole('button', { name: 'Record the delivery' }).click();
  await expect(page.getByText(/Handed over \d/)).toBeVisible();
  return deal;
}
