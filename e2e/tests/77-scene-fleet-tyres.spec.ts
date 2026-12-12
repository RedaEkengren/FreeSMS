import { test, expect, Page } from '@playwright/test';
import { owner, shopClock, signIn } from './helpers';

// The rental fleet's own tyre change. One fleet car stands on the shop's own
// summer set and has a rental booked in January; another has no set on
// record. The page for the winter change lists both as needing a change and
// says what is in storage and what is booked. Time is set aside for each
// before a date, and nothing is rented over it. The job for the change then
// holds its car for that hour and no longer -- so the car with a rental
// coming gets its job too, and the rental stands.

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

test('a fleet car on the wrong tyres is given an hour for the change, and the rental booked on it stands', async ({ page }) => {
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

  // Time is set aside for both, and for no other car in the fleet: an hour
  // each, before a date three weeks off.
  const pick = async () => {
    for (const box of await page.locator('input[name=unit]').all()) await box.uncheck();
    await row.locator('input[name=unit]').check();
    await row2.locator('input[name=unit]').check();
  };
  await pick();
  await page.locator('input[name=minutes]').fill('60');
  await page.locator('input[name=by]').fill((await shopClock(page, 21 * 24 * 60)).slice(0, 10));
  await page.getByRole('button', { name: 'Set time aside for each picked' }).click();
  await expect(page.getByText('Time set aside for 2 cars.')).toBeVisible();
  const aside = /Time set aside: (\d+) (\w+) (\d{4}) (\d\d):(\d\d) to \d\d:\d\d/;
  await expect(row).toContainText(aside);
  await expect(row2).toContainText(aside);

  // Nothing is rented over that hour: a booking that starts in the middle
  // of it is refused, and says what has the car then.
  const [, day, month, yr, hour] = (await row2.textContent())!.match(aside)!;
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  const date = `${yr}-${p(months.indexOf(month) + 1)}-${p(Number(day))}`;
  const unit2 = await row2.locator('a[href^="/rental/units/"]').getAttribute('href');
  await page.goto(unit2!);
  await open(page);
  await book.locator('input[name=from]').fill(`${date}T${hour}:30`);
  await book.locator('input[name=to]').fill(`${date}T23:30`);
  await book.locator('input[name=renter_name]').fill('Olle Olägligt');
  await book.locator('input[name=renter_phone]').fill('0707654321');
  await book.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page.getByText(/taken then by a service block/)).toBeVisible();

  // The cars come in. A job is opened for each, and both get one: the job
  // holds its car for the hour set aside, so the rental in January stands.
  await page.goto('/rental/tyres');
  await pick();
  await page.getByRole('button', { name: 'Open a job for each picked' }).click();
  await expect(page.getByText('Jobs opened: 2.')).toBeVisible();
  await expect(page.locator('div.error')).toHaveCount(0);
  for (const r of [row, row2]) {
    await expect(r.locator('.tag', { hasText: 'A job is open on it' })).toBeVisible();
    await expect(r).not.toContainText('Time set aside');
  }

  // The jobs are on the workshop's board in the shop's words, and the rental
  // desk sees both cars at the workshop.
  await page.goto('/board');
  await expect(page.locator('a.card', { hasText: plate })).toBeVisible();
  await page.locator('a.card', { hasText: plate2 }).click();
  await expect(page.getByText('Change to winter tyres').first()).toBeVisible();
  await page.goto('/rental');
  await expect(page.locator('li', { hasText: plate2 }).locator('.tag.late')).toHaveText(/workshop/i);
  await expect(page.locator('li', { hasText: plate }).filter({ hasText: category }).locator('.tag.late')).toHaveText(/workshop/i);

  // The car is held until the hour is up and not beyond, and the rental
  // booked on it is where it was.
  await page.goto(unit);
  await expect(page.getByText('Vera Vinter').first()).toBeVisible();
  await page.locator('a[href^="/vehicles/"]:not([href$="/tyres"])').first().click();
  const standing = page.locator('ul.standing li', { hasText: 'Held now for a workshop job' });
  await expect(standing).toContainText(/until \d+ \w+ \d{4} \d\d:\d\d/);
  await expect(standing).not.toContainText('no end set');
});
