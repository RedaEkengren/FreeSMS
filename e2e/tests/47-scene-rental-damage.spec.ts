import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// A tent trailer comes back with a torn cloth. The check-in shows the cloth as new
// since the check-out, finishing it opens a damage case, and the case is a
// step-by-step record, not a charge: the shop can open a workshop job on the
// same unit from it. All through the forms.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function stamp(daysAhead: number, hour: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(hour)}:00`;
}

test('a torn cloth at the return becomes a damage case, not a charge', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut tält');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // The checklist, used for both the check-out and the check-in.
  await page.goto('/checklists');
  await page.fill('input[name=name]', 'Tält');
  await page.fill('textarea[name=checkpoints]', 'Duk\nPinnar');
  await page.getByRole('button', { name: 'Make the checklist' }).click();
  await page.getByRole('link', { name: 'Tält', exact: true }).click();
  await page.locator('form[action$="/subjects"] input[value=check_out]').check();
  await page.locator('form[action$="/subjects"] input[value=check_in]').check();
  await page.getByRole('button', { name: 'Save what it is for' }).click();

  // The equipment profile uses it.
  await page.goto('/rental/settings');
  const profile = page.locator('section.card:has(h3:has-text("Equipment")) form[action^="/rental/profiles/"]').first();
  await profile.locator('select[name=check_out_template]').selectOption({ label: 'Tält' });
  await profile.locator('select[name=check_in_template]').selectOption({ label: 'Tält' });
  await profile.locator('button[type=submit]').click();

  // The tent, in the fleet, with a price.
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill('TLT 001');
  await add.locator('input[name=fleet_number]').fill('T1');
  await add.locator('input[name=category]').fill('Tält');
  await add.locator('select[name=profile]').selectOption({ label: 'Equipment' });
  await add.locator('button[type=submit]').click();
  await expect(page).toHaveURL(/\/rental\/units\/[0-9a-f-]{36}$/);
  const unit = page.url();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  await page.goto('/rental/prices');
  await open(page);
  const plan = page.locator('form[action="/rental/plans"]');
  await plan.locator('input[name=name]').fill('Dygn tält');
  await plan.locator('input[name=category]').fill('Tält');
  await plan.locator('button[type=submit]').click();
  await open(page);
  await page.locator('section.card:has(h3:has-text("Dygn tält")) form[action$="/seasons"] input[name=day]').fill('900');
  await page.locator('section.card:has(h3:has-text("Dygn tält")) form[action$="/seasons"] button[type=submit]').click();

  // Booked, and checked out.
  await page.goto(unit);
  await open(page);
  const f = page.locator('form[action="/rental/bookings"]');
  await f.locator('input[name=from]').fill(stamp(30, 9));
  await f.locator('input[name=to]').fill(stamp(31, 9));
  await f.locator('input[name=renter_name]').fill('Tina Tältare');
  await f.locator('input[name=renter_phone]').fill('0701234567');
  await f.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);
  const booking = page.url();

  const walk = async (button: string, finish: string, fail: boolean) => {
    await page.goto(booking);
    await page.getByRole('button', { name: button, exact: true }).click();
    await expect(page).toHaveURL(/\/rental\/handovers\/[0-9a-f-]{36}$/);
    for (const label of ['Duk', 'Pinnar']) {
      const item = page.locator(`.card:has(strong:text-is("${label}"))`);
      const status = fail && label === 'Duk' ? 'Fail' : 'Pass';
      await item.getByRole('button', { name: status, exact: true }).click();
    }
    if (fail) await expect(page.getByText('new since the check-out')).toBeVisible();
    await page.locator('input[name=odometer]').fill(fail ? '1200' : '1000');
    await page.locator('input[name=renter_accepted]').check();
    await page.getByRole('button', { name: finish }).click();
  };
  await walk('Check it out', 'Finish the check-out', false);
  await expect(page).toHaveURL(booking);
  await walk('Check it in', 'Finish the check-in', true);
  await expect(page).toHaveURL(booking);

  // The torn cloth is on the unit as damage, observed, and not yet a debt.
  await expect(page.getByText('Damage on the unit')).toBeVisible();
  await page.locator('a[href^="/rental/damage/"]').first().click();
  await expect(page.getByText('A damage is not a debt')).toBeVisible();

  // The same damage opens a workshop job on the same unit.
  await page.getByRole('button', { name: 'Open a workshop job on this car' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
});
