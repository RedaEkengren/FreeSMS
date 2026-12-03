import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';

// A car for sale is held for a buyer: reserved until a set time, the deposit
// recorded as the customer's money, and given back when the reservation is
// cancelled, after which the car is for sale again.

const p = (n: number) => String(n).padStart(2, '0');
const today = () => { const d = new Date(); return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`; };

test('a car is reserved with a deposit that is given back when it falls through', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }

  const plate = 'RES' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '45000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption({ index: 1 });
  await page.fill('input[name=purchased_on]', today());
  await page.fill('input[name=price]', '110000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();

  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();
  await expect(page.locator('p.waiting .tag', { hasText: 'For sale' })).toBeVisible();

  // Held for one buyer.
  const reserve = page.locator('form[action$="/reserve"]');
  await reserve.locator('input[name=holder_name]').fill('Karin Köpare');
  await reserve.locator('input[name=holder_phone]').fill('070-555 01 51');
  await reserve.getByRole('button', { name: 'Reserve the car' }).click();
  await expect(page.getByText(/Reserved for Karin Köpare until/)).toBeVisible();
  await expect(page.locator('p.waiting .tag', { hasText: 'Reserved' })).toBeVisible();

  // The deposit is recorded as the customer's money.
  const deposit = page.locator('form[action$="/deposit"]');
  await deposit.locator('input[name=amount]').fill('5000');
  await deposit.getByRole('button', { name: 'Record the deposit' }).click();
  await expect(page.getByText(/Deposit held SEK\s5,000\.00/)).toBeVisible();

  // It falls through: the deposit goes back and the car is for sale again.
  const end = page.locator('form[action$="/end"]:has(select[name=deposit])');
  await end.locator('select[name=deposit]').selectOption('refund');
  await end.locator('input[name=end_reason]').fill('Köparen ångrade sig');
  await end.getByRole('button', { name: 'Cancel the reservation' }).click();
  await expect(page.locator('p.waiting .tag', { hasText: 'For sale' })).toBeVisible();
  await expect(page.getByText('Köparen ångrade sig')).toBeVisible();
  await expect(page.getByText(/Reserved for Karin Köpare until/)).toHaveCount(0);
});
