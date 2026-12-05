import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// The rental fleet's own tyre change. One fleet car stands on the shop's own
// summer set and has a rental booked in January; another has no set on
// record. The page for the winter change lists both as needing a change,
// says what is in storage and what is booked, and opens a workshop job for
// the car that is free -- which takes it out of the rental calendar. The car
// a rental holds is named and left alone: nothing is moved or cancelled.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

const p = (n: number) => String(n).padStart(2, '0');

async function takeIn(page: Page, season: string, onCar: boolean, brand: string) {
  const take = page.locator('form[action$="/tyres"]');
  await take.locator('select[name=season]').selectOption(season);
  await take.locator('select[name=vehicle]').selectOption({ index: onCar ? 1 : 0 });
  await take.locator('input[name=brand]').fill(brand);
  await take.locator('input[name=model]').fill('Flotta');
  await take.locator('input[name=front]').fill('215/65R16 98H');
  await take.locator('select[name=rims]').selectOption('steel');
  await take.getByRole('button', { name: 'Take the set in' }).click();
}

test('a fleet car on the wrong tyres is listed, and its job takes it out of the calendar', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const rental = page.locator('form[action="/shop/modules"]:has(input[value=rental])');
  if (await rental.getByRole('button', { name: 'Switch on' }).count()) {
    await rental.locator('input[name=reason]').fill('Vi hyr ut bilar');
    await rental.getByRole('button', { name: 'Switch on' }).click();
  }

  // A car in the fleet, with a price so that it can be booked.
  const n = String(Math.floor(Math.random() * 900 + 100));
  const plate = 'DCK' + n;
  const fleetNo = 'T' + n;
  const category = 'Kombi ' + n;
  await page.goto('/rental');
  await open(page);
  const add = page.locator('form[action="/rental/units"]');
  await add.locator('input[name=registration]').fill(plate);
  await add.locator('input[name=fleet_number]').fill(fleetNo);
  await add.locator('input[name=category]').fill(category);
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
  const season = page.locator('li, section, div', { hasText: 'Dygn ' + category }).locator('form[action$="/seasons"]').last();
  await season.locator('input[name=day]').fill('500');
  await season.locator('button[type=submit]').click();

  // It stands on the shop's own summer set, and a winter set is in storage.
  await page.goto(unit);
  await page.locator('a[href^="/vehicles/"][href$="/tyres"]').click();
  await expect(page.getByRole('heading', { name: "The shop's tyres on this car" })).toBeVisible();
  const tyres = page.url();
  await takeIn(page, 'summer', true, 'Sommar' + n);
  await page.goto(tyres);
  await expect(page.locator('ul.lines li', { hasText: 'Sommar' + n })).toContainText('On ' + plate);
  await takeIn(page, 'winter_friction', false, 'Vinter' + n);
  await page.goto('/storage');
  const shelf = 'Flottans hylla ' + n;
  await page.locator('form[action="/storage"] input[name=name]').fill(shelf);
  await page.locator('form[action="/storage"] input[name=capacity]').fill('4');
  await page.getByRole('button', { name: 'Make the place' }).click();
  await page.goto('/tyres');
  await page.getByRole('link', { name: new RegExp('Vinter' + n) }).click();
  await page.locator('form[action$="/place"] select[name=place]').selectOption({ label: shelf });
  await page.getByRole('button', { name: 'Save the place' }).click();
  await expect(page.getByText('Stored in ' + shelf)).toBeVisible();

  // Somebody has it booked for three days in January, whichever January is next.
  const year = new Date().getFullYear() + 1;
  await page.goto(unit);
  await open(page);
  const book = page.locator('form[action="/rental/bookings"]');
  await book.locator('input[name=from]').fill(`${year}-01-10T09:00`);
  await book.locator('input[name=to]').fill(`${year}-01-13T09:00`);
  await book.locator('input[name=renter_name]').fill('Vera Vinter');
  await book.locator('input[name=renter_phone]').fill('0701234567');
  await book.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page.getByText('Vera Vinter').first()).toBeVisible();

  // The winter change: the car is listed first among those that need one,
  // with what it stands on, what is in storage and what is booked on it.
  await page.goto('/rental');
  await page.getByRole('link', { name: "The fleet's tyres" }).click();
  const row = page.locator('ul.lines li', { hasText: plate });
  await expect(row).toContainText('summer');
  await expect(row.locator('.tag.late', { hasText: 'Needs a change' })).toBeVisible();
  await expect(row).toContainText(/\d+ sets of the right season in storage/);
  await expect(row).toContainText('1 rentals in the winter period are booked on it');

  // Asked about the summer instead, the same car needs nothing.
  await page.locator('select[name=season]').selectOption('summer');
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await expect(row).toBeVisible();
  await expect(row.getByText('Needs a change')).toHaveCount(0);
  await page.locator('select[name=season]').selectOption('winter');
  await page.getByRole('button', { name: 'Show', exact: true }).click();

  // A second car in the fleet, with no set on record and nothing booked.
  const plate2 = 'DCL' + n;
  await page.goto('/rental');
  await open(page);
  await add.locator('input[name=registration]').fill(plate2);
  await add.locator('input[name=fleet_number]').fill('U' + n);
  await add.locator('input[name=category]').fill(category);
  await add.locator('button[type=submit]').click();
  await page.getByRole('button', { name: 'Put it in the fleet' }).click();
  await page.goto('/rental/tyres');
  const row2 = page.locator('ul.lines li', { hasText: plate2 });
  await expect(row2).toContainText('No set on record');
  await expect(row2.locator('.tag.late', { hasText: 'Needs a change' })).toBeVisible();

  // Jobs are asked for both, and for no other car in the fleet. The free car
  // gets its job. The booked one is named and left as it was: a job holds a
  // car from now until it is done, and that would run over the rental.
  for (const box of await page.locator('input[name=unit]').all()) await box.uncheck();
  await row.locator('input[name=unit]').check();
  await row2.locator('input[name=unit]').check();
  await page.getByRole('button', { name: 'Open a job for each picked' }).click();
  await expect(page.getByText('Jobs opened: 1.')).toBeVisible();
  const left = page.locator('div.error');
  await expect(left).toContainText('A rental holds these cars then, so nothing was moved or cancelled.');
  await expect(left.getByRole('link', { name: new RegExp(plate) })).toBeVisible();
  await expect(left.getByRole('link', { name: new RegExp(plate2) })).toHaveCount(0);

  // The job is on the workshop's board in the shop's words, and the rental
  // desk sees the car at the workshop; the booked car is still available and
  // still booked.
  await page.goto('/board');
  await expect(page.locator('a.card', { hasText: plate2 })).toBeVisible();
  await page.locator('a.card', { hasText: plate2 }).click();
  await expect(page.getByText('Change to winter tyres').first()).toBeVisible();
  await page.goto('/rental');
  await expect(page.locator('li', { hasText: plate2 }).locator('.tag.late')).toHaveText(/workshop/i);
  await expect(page.locator('li', { hasText: plate }).filter({ hasText: category }).locator('.tag')).toHaveText(/available/i);
  await expect(page.getByText('Vera Vinter').first()).toBeVisible();
});
