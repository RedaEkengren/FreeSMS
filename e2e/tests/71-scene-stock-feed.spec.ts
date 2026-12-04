import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { dealerOn, day } from './dealer';

// The dealer's own website reads the cars for sale from a feed. It is shut
// until the shop publishes it, it says what a buyer may know -- price,
// description, equipment -- and never what the car cost, and a car that is
// reserved drops out of it.

test('the stock feed is shut until published, and never says what a car cost', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  // A car bought for 61 234 and offered at 99 000, with a description.
  const plate = 'FLO' + String(Math.floor(Math.random() * 900 + 100));
  const words = 'En ägare, servad enligt bok ' + plate;
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=make]', 'Volvo');
  await page.fill('input[name=model]', 'V60');
  await page.fill('input[name=odometer]', '88000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption('private');
  await page.fill('input[name=purchased_on]', day());
  await page.fill('input[name=price]', '61234');
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  const unit = page.url();
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();
  const listing = page.locator('form[action$="/listing"]');
  await listing.locator('input[name=asking_price]').fill('99000');
  await listing.locator('textarea[name=equipment]').fill('Dragkrok\nVinterhjul');
  await listing.locator('textarea[name=description]').fill(words);
  await listing.getByRole('button', { name: 'Save how it is offered' }).click();

  // Not published: there is no feed.
  const feed = page.locator('form[action="/cars/feed"]');
  await page.goto('/cars/stock');
  await feed.locator('input[name=published]').uncheck();
  await feed.getByRole('button', { name: 'Save the feed' }).click();
  expect((await page.request.get('/feed/v1/stock.json')).status()).not.toBe(200);

  // Published and open: the car is there as a buyer may see it.
  await page.goto('/cars/stock');
  await feed.locator('input[name=published]').check();
  await feed.locator('input[name=open]').check();
  await feed.getByRole('button', { name: 'Save the feed' }).click();
  const res = await page.request.get('/feed/v1/stock.json');
  expect(res.status()).toBe(200);
  const body = await res.text();
  const cars = JSON.parse(body).cars ?? JSON.parse(body);
  const car = (cars as any[]).find((c) => c.description === words);
  expect(car).toBeTruthy();
  expect(car.make).toBe('Volvo');
  expect(car.price_minor_including_vat).toBe(9900000);
  expect(car.equipment).toEqual(['Dragkrok', 'Vinterhjul']);
  // Never what it cost, who sold it, or its plate.
  expect(body).not.toContain('6123400');
  expect(body).not.toContain('61234');
  expect(body).not.toContain('Sven Säljare');
  expect(body).not.toContain(plate.slice(0, 3) + ' ' + plate.slice(3));

  // Reserved: it drops out of the feed.
  await page.goto(unit);
  const reserve = page.locator('form[action$="/reserve"]');
  await reserve.locator('input[name=holder_name]').fill('Karin Köpare');
  await reserve.getByRole('button', { name: 'Reserve the car' }).click();
  const after = await (await page.request.get('/feed/v1/stock.json')).text();
  expect(after).not.toContain(words);
});
