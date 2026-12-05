import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { dealerOn, day } from './dealer';

// The sign in the windscreen comes from the car's own record: what it is,
// what it has done, what it has, and the price with VAT -- never what the
// shop paid for it. A car with no asking price yet gets a sign that says to
// ask, not a made-up number.

test('the price sign is printed from the car as it is offered, and never says what it cost', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  const plate = 'SKY' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=make]', 'Volvo');
  await page.fill('input[name=model]', 'V90');
  await page.fill('input[name=odometer]', '123400');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption('private');
  await page.fill('input[name=purchased_on]', day());
  await page.fill('input[name=price]', '151234');
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  const unit = page.url();
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();

  // No asking price yet: the sign says to ask.
  await page.goto(unit);
  await page.getByRole('link', { name: 'Price sign' }).click();
  const sign = page.locator('.price-sign');
  await expect(sign.getByRole('heading', { level: 1 })).toHaveText('Volvo V90');
  await expect(sign.locator('p.price')).toHaveText('Ask for the price');

  // Offered: price, variant, colour and equipment, entered once on the car.
  await page.getByRole('link', { name: 'Back to the car' }).click();
  await expect(page).toHaveURL(unit);
  const listing = page.locator('form[action$="/listing"]');
  await listing.locator('input[name=asking_price]').fill('189900');
  await listing.locator('input[name=variant]').fill('D4 Momentum');
  await listing.locator('input[name=colour]').fill('Mörkblå');
  await listing.locator('textarea[name=equipment]').fill('Dragkrok\nVinterhjul\nBackkamera');
  await listing.getByRole('button', { name: 'Save how it is offered' }).click();

  await page.goto(unit);
  await page.getByRole('link', { name: 'Price sign' }).click();
  await expect(sign.getByRole('heading', { level: 1 })).toHaveText('Volvo V90 D4 Momentum');
  await expect(sign.locator('p.price')).toHaveText(/SEK\s189,900\.00/);
  await expect(sign).toContainText('Price including VAT');
  await expect(sign.locator('li', { hasText: 'Odometer' })).toContainText(/123[,\s]?400 km/);
  await expect(sign.locator('li', { hasText: 'Colour' })).toContainText('Mörkblå');
  for (const item of ['Dragkrok', 'Vinterhjul', 'Backkamera']) {
    await expect(sign.locator('h2:has-text("Equipment") + ul li', { hasText: item })).toHaveCount(1);
  }
  await expect(sign).toContainText(/Printed \d/);
  // What the shop paid is on no part of the page.
  expect(await page.content()).not.toMatch(/151[,\s. ]?234/);

  // The price is lowered on the car, and the next sign printed has it.
  await page.goto(unit);
  await listing.locator('input[name=asking_price]').fill('179900');
  await listing.getByRole('button', { name: 'Save how it is offered' }).click();
  await page.goto(unit);
  await page.getByRole('link', { name: 'Price sign' }).click();
  await expect(sign.locator('p.price')).toHaveText(/SEK\s179,900\.00/);
  await expect(sign.getByRole('heading', { level: 1 })).toHaveText('Volvo V90 D4 Momentum');
});
