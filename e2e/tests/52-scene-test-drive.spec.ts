import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';

// A test drive is a booking on the car with its own paperwork: the licence is
// checked, the agreement made and signed, the keys go out with the odometer
// read and come back with it read again.

const p = (n: number) => String(n).padStart(2, '0');
const day = (plus: number) => { const d = new Date(Date.now() + plus * 86400000); return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`; };

test('a test drive goes out with a checked licence and comes back with its kilometres', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }

  const plate = 'PRO' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '72000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption({ index: 1 });
  await page.fill('input[name=purchased_on]', day(0));
  await page.fill('input[name=price]', '90000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();

  // Booked on the car, for a named driver.
  await page.goto('/cars/test-drives/new');
  await page.fill('input[name=name]', 'Tess Provkörare');
  await page.fill('input[name=phone]', '070-555 01 52');
  await page.locator('select[name=unit]').selectOption({ label: await page.locator('select[name=unit] option', { hasText: plate }).innerText() });
  await page.fill('input[name=area]', 'Inom kommunen');
  await page.getByRole('button', { name: 'Book the test drive' }).click();
  await expect(page.getByRole('heading', { name: new RegExp('Test drive: .*' + plate) })).toBeVisible();
  await expect(page.getByText('Not checked')).toBeVisible();

  // The licence is checked: what was seen, never its number.
  const licence = page.locator('form[action$="/licence"]');
  await licence.locator('input[name=id_checked]').check();
  await licence.locator('input[name=valid_until]').fill(day(400));
  await licence.locator('input[name=age_ok]').check();
  await licence.getByRole('button', { name: 'Record the check' }).click();
  await expect(page.locator('ul.lines li', { hasText: 'Licence' }).getByText('Checked', { exact: true })).toBeVisible();

  // The agreement is made and signed.
  await page.locator('details', { hasText: 'Make the agreement' }).locator('summary').click();
  await page.getByRole('button', { name: 'Make the agreement' }).click();
  await page.locator('details', { has: page.locator('form[action$="/signed"]') }).locator('summary').click();
  await page.locator('form[action$="/signed"]').getByRole('button', { name: 'Record the signature' }).click();
  await expect(page.locator('ul.lines li', { hasText: 'Agreement' }).getByText('Signed', { exact: true })).toBeVisible();

  // Keys out with the odometer read, and back with it read again.
  await page.locator('form[action$="/start"] input[name=km]').fill('72000');
  await page.getByRole('button', { name: 'Hand the keys over' }).click();
  await expect(page.getByText('72000 km')).toBeVisible();
  await page.locator('form[action$="/return"] input[name=km]').fill('72018');
  await page.getByRole('button', { name: 'Take the keys back' }).click();
  await expect(page.locator('ul.lines li', { hasText: 'Odometer back' })).toContainText('72018 km');
});
