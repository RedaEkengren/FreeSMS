import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// A rental deposit is the customer's money until a settled claim is set
// against it. The desk asks for one, records the money received and gives
// part of it back with a reason; the booking says what is still held for the
// customer. It adds a van of its own to the fleet.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function stamp(daysAhead: number, hour: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(hour)}:00`;
}

test('a deposit is asked for, received and part of it given back', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut bilar');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // A van of its own, in the fleet, with a price. The trailer of the damage
  // scene has a workshop job open and is taken for good.
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill('DEP 001');
  await add.locator('input[name=fleet_number]').fill('D1');
  await add.locator('input[name=category]').fill('Depositionsvan');
  await add.locator('button[type=submit]').click();
  await expect(page).toHaveURL(/\/rental\/units\/[0-9a-f-]{36}$/);
  const unit = page.url();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  await page.goto('/rental/prices');
  await open(page);
  const plan = page.locator('form[action="/rental/plans"]');
  await plan.locator('input[name=name]').fill('Dygn depositionsvan');
  await plan.locator('input[name=category]').fill('Depositionsvan');
  await plan.locator('button[type=submit]').click();
  await open(page);
  await page.locator('section.card:has(h3:has-text("Dygn depositionsvan")) form[action$="/seasons"] input[name=day]').fill('500');
  await page.locator('section.card:has(h3:has-text("Dygn depositionsvan")) form[action$="/seasons"] button[type=submit]').click();

  await page.goto(unit);
  await open(page);
  const f = page.locator('form[action="/rental/bookings"]');
  await f.locator('input[name=from]').fill(stamp(60, 9));
  await f.locator('input[name=to]').fill(stamp(61, 9));
  await f.locator('input[name=renter_name]').fill('Dag Deposition');
  await f.locator('input[name=renter_phone]').fill('0701234567');
  await f.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);

  await open(page);
  const ask = page.locator('form[action$="/deposit/require"]');
  await ask.locator('input[name=amount]').fill('3000');
  await ask.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Held for the customer')).toBeVisible();

  await open(page);
  const receive = page.locator('form[action$="/deposit/receive"]');
  await receive.locator('input[name=amount]').fill('3000');
  await receive.getByRole('button', { name: 'Record it' }).click();
  await expect(page.locator('dd', { hasText: /3[\s,]?000/ }).first()).toBeVisible();

  await open(page);
  const back = page.locator('form[action$="/deposit/refund"]').first();
  await back.locator('input[name=amount]').fill('2000');
  await back.locator('input[name=reason]').fill('Släpet återlämnat helt');
  await back.getByRole('button', { name: 'Give it back' }).click();
  await expect(page.locator('dt:has-text("Given back") + dd')).toContainText(/2[\s,]?000/);
  await expect(page.locator('dt:has-text("Held for the customer") + dd')).toContainText(/1[\s,]?000/);
});
