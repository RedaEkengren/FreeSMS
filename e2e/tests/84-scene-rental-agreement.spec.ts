import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// A unit whose profile asks for a licence check is not handed over until
// every driver named has shown a licence that holds for this rental. Nobody
// can let that go, the owner included. The agreement is frozen from the
// booking, and a change afterwards is a new version beside the old one.

const n = String(Math.floor(Math.random() * 900 + 100));
const profile = 'Lätt släp ' + n;
const category = 'Avtalssläp ' + n;
const renter = 'Disa Dragkrok';
const extra = 'Ebbe Extraförare';

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function day(daysAhead: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (v: number) => String(v).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

test('a rental is handed over only once every driver has shown a licence that lasts it', async ({ page }) => {
  test.setTimeout(60_000);
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut bilar');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // A profile of the shop's own: every driver's licence is checked, B or
  // BE is accepted, and nobody under 18 drives it.
  await page.goto('/rental/settings');
  await open(page);
  const fresh = page.locator('form[action="/rental/profiles"]');
  await fresh.locator('input[name=name]').fill(profile);
  await fresh.locator('select[name=base]').selectOption({ index: (await fresh.locator('select[name=base] option').count()) - 1 });
  await fresh.getByRole('button', { name: 'Add the profile' }).click();
  const card = () => page.locator(`section.card:has(h3:has-text("${profile}")) form[action^="/rental/profiles/"]`);
  await expect(card()).toHaveCount(1);
  for (const rule of ['permit_required', 'reporting_required', 'insurance_required', 'winter_tyres_required']) {
    await card().locator(`input[name=${rule}]`).uncheck();
  }
  await card().locator('input[name=licence_check_required]').check();
  for (const c of await card().locator('input[name=licence_categories]:checked').all()) await c.uncheck();
  await card().locator('input[name=licence_categories][value=B]').check();
  await card().locator('input[name=licence_categories][value=BE]').check();
  await card().locator('input[name=minimum_age]').fill('18');
  await card().getByRole('button', { name: 'Save as a new version' }).click();
  await expect(card().locator('input[name=licence_check_required]')).toBeChecked();

  // A unit under it, at 400 kronor a day.
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill('AVT ' + n);
  await add.locator('input[name=fleet_number]').fill('A' + n);
  await add.locator('input[name=category]').fill(category);
  await add.locator('select[name=profile]').selectOption({ label: profile });
  await add.locator('button[type=submit]').click();
  await expect(page).toHaveURL(/\/rental\/units\/[0-9a-f-]{36}$/);
  const unit = page.url();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  await page.goto('/rental/prices');
  await open(page);
  const plan = page.locator('form[action="/rental/plans"]');
  await plan.locator('input[name=name]').fill('Dygn ' + category);
  await plan.locator('input[name=category]').fill(category);
  await plan.locator('button[type=submit]').click();
  await open(page);
  const season = `section.card:has(h3:has-text("Dygn ${category}")) form[action$="/seasons"]`;
  await page.locator(`${season} input[name=day]`).fill('400');
  await page.locator(`${season} button[type=submit]`).click();

  // Booked for two days.
  await page.goto(unit);
  await open(page);
  const f = page.locator('form[action="/rental/bookings"]');
  await f.locator('input[name=from]').fill(day(70) + 'T09:00');
  await f.locator('input[name=to]').fill(day(72) + 'T09:00');
  await f.locator('input[name=renter_name]').fill(renter);
  await f.locator('input[name=renter_phone]').fill('0701234569');
  await f.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);

  const missing = page.locator('h2:has-text("Before handover") + ul.lines > li');
  const out = page.getByRole('button', { name: 'Check it out' });
  const driver = (who: string) => page.locator('h2:has-text("Drivers") + ul.lines > li', { hasText: who });

  // Nobody is named to drive: that alone stops the handover.
  await expect(missing).toContainText(['No driver is named for the rental.']);
  await expect(out).toBeDisabled();

  // The renter drives, and somebody else may as well.
  await open(page);
  let named = page.locator('form[action$="/drivers"]');
  await named.locator('select[name=party]').selectOption({ label: renter });
  await named.locator('input[name=main]').check();
  await named.getByRole('button', { name: 'Add the driver' }).click();
  await expect(driver(renter)).toContainText('main driver');
  await open(page);
  named = page.locator('form[action$="/drivers"]');
  await named.locator('input[name=name]').fill(extra);
  await named.getByRole('button', { name: 'Add the driver' }).click();
  await expect(driver(extra).locator('.tag')).toHaveText('licence not checked');
  await expect(missing).toContainText([
    `${renter} has not shown a valid licence for this rental.`,
    `${extra} has not shown a valid licence for this rental.`,
  ]);
  // Not the owner's to let go.
  await expect(missing.locator('summary', { hasText: 'Let it go for this rental' })).toHaveCount(0);
  await expect(out).toBeDisabled();

  // A licence that runs out the day before the rental ends does not pass.
  const check = async (who: string, until: string) => {
    await open(page);
    const c = driver(who).locator('form[action$="/check"]');
    await c.locator('input[name=age_ok]').check();
    await c.locator('input[name=categories][value=B]').check();
    await c.locator('input[name=valid_until]').fill(until);
    await c.getByRole('button', { name: 'Record the check' }).click();
  };
  await check(renter, day(71));
  await expect(driver(renter).locator('.tag')).toHaveText('licence check failed');
  await expect(driver(renter)).toContainText('The licence is not valid for the whole rental.');
  await expect(out).toBeDisabled();

  // One that lasts does.
  await check(renter, day(800));
  await expect(driver(renter).locator('.tag')).toHaveText('licence checked');
  await expect(driver(renter)).toContainText(owner.name);
  // The other driver still has not shown theirs, and still stops it.
  await expect(missing).toHaveCount(1);
  await expect(missing).toContainText(extra);
  await expect(out).toBeDisabled();

  // Taken off the rental, with a reason: now it can go.
  await open(page);
  const off = driver(extra).locator('form[action$="/remove"]');
  await off.locator('input[name=reason]').fill('Kör inte ändå');
  await off.getByRole('button', { name: 'Take off the rental' }).click();
  await expect(driver(extra).locator('.tag')).toHaveText('taken off');
  await expect(missing).toHaveCount(0);
  await expect(out).toBeEnabled();

  // The agreement, frozen from the booking: who rents, who drives, the
  // unit and the price.
  const booking = page.url();
  const make = page.locator('form[action$="/agreement"]');
  await make.locator('select[name=template]').selectOption({ label: 'Rental agreement, consumer (requires legal review)' });
  await make.getByRole('button', { name: 'Make the agreement' }).click();
  // It opens as the document it is.
  await expect(page).toHaveURL(/\/contracts\/[0-9a-f-]{36}$/);
  const text = await page.locator('main').innerText();
  expect(text).toContain(renter);
  expect(text).not.toContain(extra);
  expect(text).toContain('Unit: A' + n + ', AVT ' + n);
  expect(text).toContain('Drivers: ' + renter + '.');
  expect(text).toMatch(/800[.,]00/);
  expect(text).toContain('requires legal review');

  // On the booking it stands as not signed. The renter is on it twice,
  // as who rents and as who drives, and accepts as each, in person.
  await page.goto(booking);
  const agreement = page.locator('h2:has-text("Agreement") ~ div.row');
  await expect(agreement).toHaveCount(1);
  await expect(agreement.locator('.tag')).toHaveText('Not signed by anybody yet');
  const accept = page.getByRole('button', { name: 'Record that it was accepted' });
  await expect(accept).toHaveCount(2);
  await accept.first().click();
  await expect(agreement.locator('.tag')).toHaveText('Signed by some of the parties');
  await accept.first().click();
  await expect(agreement.locator('.tag')).toHaveText('Signed by every party');
  await expect(accept).toHaveCount(0);

  // A change is a new version; the old one stays, marked replaced.
  await page.locator('form[action$="/agreement"]').getByRole('button', { name: 'Make a new version' }).click();
  await page.goto(booking);
  await expect(agreement).toHaveCount(2);
  await expect(agreement.locator('.tag', { hasText: 'replaced' })).toHaveCount(1);
  await expect(agreement.first().locator('.tag')).toHaveText('Not signed by anybody yet');
});
