import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// A rental unit cannot be handed to two renters at once: the second booking
// over the same time is refused with the reason, and one that starts after
// the first ends is accepted. The shop switches the Rental module on, adds a
// van to the fleet, prices it and books it, all through the forms.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function stamp(daysAhead: number, hour: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(hour)}:00`;
}

test('a van cannot be rented to two people at once', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut bilar');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // The van, in the fleet, with a price.
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill('HYR 001');
  await add.locator('input[name=fleet_number]').fill('V1');
  await add.locator('input[name=category]').fill('Liten van');
  await add.locator('button[type=submit]').click();
  await expect(page).toHaveURL(/\/rental\/units\/[0-9a-f-]{36}$/);
  const unit = page.url();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  await page.goto('/rental/prices');
  await open(page);
  const plan = page.locator('form[action="/rental/plans"]');
  await plan.locator('input[name=name]').fill('Dygn liten van');
  await plan.locator('input[name=category]').fill('Liten van');
  await plan.locator('button[type=submit]').click();
  await open(page);
  await page.locator('form[action$="/seasons"] input[name=day]').first().fill('400');
  await page.locator('form[action$="/seasons"] button[type=submit]').first().click();

  // The first renter has the van for two days.
  const book = async (from: string, to: string, name: string) => {
    await page.goto(unit);
    await open(page);
    const f = page.locator('form[action="/rental/bookings"]');
    await f.locator('input[name=from]').fill(from);
    await f.locator('input[name=to]').fill(to);
    await f.locator('input[name=renter_name]').fill(name);
    await f.locator('input[name=renter_phone]').fill('0701234567');
    await f.getByRole('button', { name: 'Book', exact: true }).click();
  };
  await book(stamp(10, 9), stamp(12, 9), 'Rita Hyrare');
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);
  await expect(page.getByText('Rita Hyrare').first()).toBeVisible();

  // A second renter over the same time is turned away, and nothing is made.
  await book(stamp(11, 9), stamp(13, 9), 'Ture Tvåan');
  await expect(page).not.toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);
  await expect(page.getByText('it is taken then by a rental')).toBeVisible();

  // After the first has ended, and the van has been cleaned, it is free again.
  await book(stamp(14, 9), stamp(15, 9), 'Ture Tvåan');
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);
});
