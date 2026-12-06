import { test, expect } from '@playwright/test';
import { owner, tech, signIn, signOut } from './helpers';
import { dealerOn } from './dealer';

// The help is in the product, a part for each kind of work. The parts for
// selling cars and for renting out are there only in a shop that runs them,
// for somebody who works in them; for anybody else they are not there at all.

test('the help has a part for each kind of work the shop runs, and only for who works in it', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut bilar');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // The owner opens on their own part, and is offered every other.
  await page.goto('/help');
  await expect(page.getByRole('heading', { level: 2, name: 'For the owner' })).toBeVisible();
  const parts = page.locator('main p.waiting').first().getByRole('link');
  await expect(parts).toHaveText(['At the counter', 'In the workshop', 'For the owner', 'Selling cars', 'Renting out']);

  // Selling cars: from the bid to the handover, in the order it is done.
  await page.getByRole('link', { name: 'Selling cars' }).click();
  await expect(page).toHaveURL(/\/help\/cars$/);
  const steps = page.locator('main ol.lines > li > b');
  await expect(steps).toHaveText([
    'Work out the most the car may cost',
    'Record the car you bought',
    'Get it ready',
    'Put it up for sale',
    'Follow the lead',
    'Sell it and hand it over',
  ]);

  // Renting out: from the fleet to the invoice.
  await page.getByRole('link', { name: 'Renting out' }).click();
  await expect(page).toHaveURL(/\/help\/rental$/);
  await expect(steps).toHaveText([
    'Put a unit in the fleet',
    'Book it',
    'See what is missing before handover',
    'Check it out',
    'Check it in',
    'Invoice the rental',
  ]);
  await expect(page.locator('main ol.lines')).toContainText("A deposit is the renter's money");
  // What works without a connection is said on every part.
  await expect(page.getByRole('heading', { name: 'When the connection drops' })).toBeVisible();
  await signOut(page);

  // A technician opens on the workshop's part, is offered neither of the
  // other two, and has no such pages.
  await signIn(page, tech);
  await page.goto('/help');
  await expect(page.getByRole('heading', { level: 2, name: 'In the workshop' })).toBeVisible();
  await expect(page.locator('main p.waiting').first().getByRole('link')).toHaveText(['At the counter', 'In the workshop']);
  for (const part of ['/help/cars', '/help/rental', '/help/owner']) {
    const res = await page.goto(part);
    expect(res?.status(), part).not.toBe(200);
    await expect(page.locator('main ol.lines')).toHaveCount(0);
  }
});
