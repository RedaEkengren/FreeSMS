import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// The price of a rental is agreed when it is booked. Raising the plan
// afterwards changes the next booking, not this one, and the invoice made at
// the return carries the price that was agreed.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function stamp(daysAhead: number, hour: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(hour)}:00`;
}

test('a rental is invoiced at the price agreed when it was booked', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut släp');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // The equipment profile needs a checklist for the handovers; an earlier
  // scene may have chosen one already.
  await page.goto('/rental/settings');
  const profile = () => page.locator('section.card:has(h3:has-text("Equipment")) form[action^="/rental/profiles/"]').first();
  if (!(await profile().locator('select[name=check_out_template]').inputValue())) {
    await page.goto('/checklists');
    await page.fill('input[name=name]', 'Släp');
    await page.fill('textarea[name=checkpoints]', 'Belysning\nDäck');
    await page.getByRole('button', { name: 'Make the checklist' }).click();
    await page.getByRole('link', { name: 'Släp', exact: true }).click();
    await page.locator('form[action$="/subjects"] input[value=check_out]').check();
    await page.locator('form[action$="/subjects"] input[value=check_in]').check();
    await page.getByRole('button', { name: 'Save what it is for' }).click();
    await page.goto('/rental/settings');
    await profile().locator('select[name=check_out_template]').selectOption({ label: 'Släp' });
    await profile().locator('select[name=check_in_template]').selectOption({ label: 'Släp' });
    await profile().locator('button[type=submit]').click();
  }

  // A trailer in the fleet, at 500 a day.
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill('SLP 001');
  await add.locator('input[name=fleet_number]').fill('S1');
  await add.locator('input[name=category]').fill('Släp');
  await add.locator('select[name=profile]').selectOption({ label: 'Equipment' });
  await add.locator('button[type=submit]').click();
  await expect(page).toHaveURL(/\/rental\/units\/[0-9a-f-]{36}$/);
  const unit = page.url();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  const season = 'section.card:has(h3:has-text("Dygn släp")) form[action$="/seasons"]';
  await page.goto('/rental/prices');
  await open(page);
  const plan = page.locator('form[action="/rental/plans"]');
  await plan.locator('input[name=name]').fill('Dygn släp');
  await plan.locator('input[name=category]').fill('Släp');
  await plan.locator('button[type=submit]').click();
  await open(page);
  await page.locator(`${season} input[name=day]`).fill('500');
  await page.locator(`${season} button[type=submit]`).click();

  // Booked for two days: 1 000 kronor.
  await page.goto(unit);
  await open(page);
  const f = page.locator('form[action="/rental/bookings"]');
  await f.locator('input[name=from]').fill(stamp(40, 9));
  await f.locator('input[name=to]').fill(stamp(42, 9));
  await f.locator('input[name=renter_name]').fill('Sixten Släpare');
  await f.locator('input[name=renter_phone]').fill('0701234567');
  await f.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);
  const booking = page.url();
  const total = page.locator('dl dd').first();
  await expect(total).toContainText(/1,000\.00/);

  // The plan is raised afterwards. The booking keeps what was agreed.
  await page.goto('/rental/prices');
  await open(page);
  // A plan's prices change from a day: from tomorrow it is 800 a day.
  // The day after the shop's own today, which the form offers: the test
  // machine's clock may be on another day than the shop's.
  const shopToday = await page.locator(`${season} input[name=valid_from]`).inputValue();
  const next = new Date(Date.parse(shopToday + 'T00:00:00Z') + 86400000).toISOString().slice(0, 10);
  await page.locator(`${season} input[name=valid_from]`).fill(next);
  await page.locator(`${season} input[name=day]`).fill('800');
  await page.locator(`${season} button[type=submit]`).click();
  await expect(page.locator('section.card:has(h3:has-text("Dygn släp"))')).toContainText(/800\.00/);
  await page.goto(booking);
  await expect(page.getByText('Agreed when it was booked. A later change to a plan or an extra does not change it.')).toBeVisible();
  await expect(total).toContainText(/1,000\.00/);

  // Out and back, whatever the profile's checklist asks.
  const walk = async (button: string, finish: string) => {
    await page.goto(booking);
    await page.getByRole('button', { name: button, exact: true }).click();
    await expect(page).toHaveURL(/\/rental\/handovers\/[0-9a-f-]{36}$/);
    for (;;) {
      const pass = page.locator('.card:not(:has(.tag.ok))').getByRole('button', { name: 'Pass', exact: true });
      const left = await pass.count();
      if (!left) break;
      await pass.first().click();
      if ((await pass.count()) >= left) break;
    }
    await page.locator('input[name=odometer]').fill('500');
    await page.locator('input[name=renter_accepted]').check();
    await page.getByRole('button', { name: finish }).click();
    await expect(page).toHaveURL(booking);
  };
  await walk('Check it out', 'Finish the check-out');
  await walk('Check it in', 'Finish the check-in');

  // Invoiced at the return: the rent as it was booked.
  await page.getByRole('button', { name: 'Invoice what is not invoiced yet' }).click();
  const invoice = page.locator('#invoices + ul.lines li').first();
  await expect(invoice).toContainText(/1,000\.00/);
  await invoice.getByRole('link').click();
  await expect(page).toHaveURL(/\/invoices\/[0-9a-f-]{36}/);
  await expect(page.getByText(/1,000\.00/).first()).toBeVisible();
  await expect(page.getByText(/1,600\.00/)).toHaveCount(0);
});
