import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// A fleet car's service falls due and the rental calendar sets time aside for
// it before the date: the owner gives the unit a service plan and says when it
// was last done, and the service page offers to set time aside and then lets
// the desk confirm it.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}


test('a service that falls due gets time set aside in the rental calendar', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut bilar');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }
  // A car of its own in the fleet, with nothing booked on it.
  const n = String(Math.floor(Math.random() * 900 + 100));
  const plate = 'SRV' + n;
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill(plate);
  await add.locator('input[name=fleet_number]').fill('S' + n);
  await add.locator('input[name=category]').fill('Servicebil');
  await add.locator('button[type=submit]').click();
  await expect(page).toHaveURL(/\/rental\/units\/[0-9a-f-]{36}$/);
  const unit = page.url();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  await open(page);

  const plan = page.locator('form[action$="/service-plan"]');
  await plan.locator('input[name=months]').fill('12');
  await plan.locator('input[name=hours]').fill('4');
  await plan.getByRole('button', { name: 'Save the plan' }).click();

  await open(page);
  // Last done a year ago less a week: due in about a week.
  const done = page.locator('form[action$="/service-done"]');
  const lastYear = new Date();
  lastYear.setFullYear(lastYear.getFullYear() - 1);
  lastYear.setDate(lastYear.getDate() + 7);
  const p = (n: number) => String(n).padStart(2, '0');
  await done.locator('input[name=done_on]').fill(`${lastYear.getFullYear()}-${p(lastYear.getMonth() + 1)}-${p(lastYear.getDate())}`);
  await done.getByRole('button', { name: 'Record it' }).click();

  // Falling due, with nothing set aside; one click sets time aside and the
  // desk can confirm it.
  await page.goto('/rental/service');
  const row = page.locator('ul.lines > li', { hasText: plate });
  await expect(page.getByRole('button', { name: 'Set time aside' })).toBeVisible();
  await expect(row.getByRole('button', { name: 'Confirm the time' })).toHaveCount(0);
  await expect(row).toContainText('No time set aside');
  await page.getByRole('button', { name: 'Set time aside' }).click();
  await expect(row.getByRole('button', { name: 'Confirm the time' })).toBeVisible();
  await expect(row).toContainText('Time is set aside');

  // The car comes in and a job is opened for the service. It holds the car
  // for the four hours the plan gives and not with no end, so whatever is
  // booked on the car after that stands.
  await row.getByRole('button', { name: 'Open a workshop job for it' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  await page.goto(unit);
  await page.locator('a[href^="/vehicles/"]:not([href$="/tyres"])').first().click();
  const held = page.locator('ul.standing li', { hasText: 'Held now for a workshop job' });
  await expect(held).toContainText(/until \d+ \w+ \d{4} \d\d:\d\d/);
  await expect(held).not.toContainText('no end set');
});
