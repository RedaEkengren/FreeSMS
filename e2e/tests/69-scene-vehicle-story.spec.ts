import { test, expect } from '@playwright/test';
import { owner, tech, signIn, signOut } from './helpers';
import { carForSale, dealerOn } from './dealer';

// One vehicle, one story: what happened to it in stock and in the rental
// fleet is on the vehicle's own page, in order, each entry leading to where
// it is read in full. A technician opening the same vehicle is told none of
// it. Above the story is where the vehicle stands now, a dimension at a
// time, under the same rule. Runs after 59, which rented the trailer SLP 001 out and took it back.

test('a vehicle page tells what happened to it across the parts, to whoever may open them', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'HIS', '50000');

  // The stock car's own page: bought, then put up for sale.
  await page.getByRole('link', { name: 'The vehicle', exact: true }).click();
  await expect(page).toHaveURL(/\/vehicles\/[0-9a-f-]{36}$/);
  const car = page.url();
  const story = page.locator('h2:has-text("What has happened to it") ~ ul.lines').first();
  await expect(story.getByRole('link', { name: 'Bought into stock' })).toBeVisible();
  await expect(story.getByRole('link', { name: 'Put up for sale' })).toBeVisible();
  // Between them, Core's own: the plate it was registered with and what its
  // odometer was read at when it was bought. They lead nowhere; this page
  // is theirs.
  await expect(story.getByText('Registered as ' + plate)).toBeVisible();
  await expect(story.getByText('Odometer read: 64\u00a0000 km')).toBeVisible();
  await expect(story.getByRole('link', { name: /Registered as|Odometer read/ })).toHaveCount(0);
  // Above the story, where it stands now, a dimension at a time: in the
  // stock, for sale, and nothing about a workshop it is not in.
  const dim = (name: string) =>
    page.locator('h2:has-text("Where it stands now") + ul.lines > li').filter({ has: page.locator('.tag', { hasText: new RegExp('^' + name + '$') }) });
  const stock = dim('Car sales');
  await expect(stock.getByRole('link', { name: 'In the sales stock' })).toBeVisible();
  await expect(stock.locator('.tag.running')).toHaveText('For sale');
  await expect(dim('Workshop')).toHaveCount(0);
  await expect(dim('Availability')).toHaveCount(0);

  // A job is opened on it: now it is in the workshop as well, and held
  // for the job with no end set. Still in the stock: both are so.
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('[name=complaint]', 'Rekond inför försäljning');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  const job = page.url();
  await page.goto(car);
  await expect(dim('Workshop').getByRole('link', { name: /^In on job #\d+$/ })).toHaveAttribute('href', new URL(job).pathname);
  await expect(dim('Availability')).toContainText('Held now for a workshop job');
  await expect(dim('Availability')).toContainText('no end set');
  await expect(stock).toHaveCount(1);

  // An entry leads to where it is read in full.
  await story.getByRole('link', { name: 'Put up for sale' }).click();
  await expect(page).toHaveURL(/\/cars\/stock\/[0-9a-f-]{36}$/);
  await expect(page.getByRole('heading', { name: plate })).toBeVisible();

  // The rented trailer's page: into the fleet, out, and back.
  await page.goto('/rental');
  await page.locator('a[href^="/rental/units/"]', { hasText: 'S1' }).first().click();
  await page.locator('a[href^="/vehicles/"]', { hasText: 'SLP 001' }).first().click();
  const rented = page.locator('h2:has-text("What has happened to it") ~ ul.lines').first();
  await expect(rented.getByText('Put in the rental fleet as S1')).toBeVisible();
  await expect(rented.getByRole('link', { name: 'Rented out' })).toBeVisible();
  await expect(rented.getByRole('link', { name: 'Back from a rental' })).toBeVisible();
  await expect(dim('Rental').first()).toContainText('In the rental fleet as S1');
  // Never who rented it.
  await expect(rented).not.toContainText('Sixten');
  await signOut(page);

  // A technician opens the same car: none of the stock story is there.
  await signIn(page, tech);
  await page.goto(car);
  await expect(page.getByRole('heading', { name: 'What has happened to it' })).toHaveCount(0);
  expect(await page.content()).not.toContain('Bought into stock');
  // Where it stands is the job and the hold for it, and not the stock.
  await expect(dim('Workshop')).toContainText(/In on job #\d+/);
  await expect(dim('Availability')).toContainText('Held now for a workshop job');
  await expect(dim('Car sales')).toHaveCount(0);
  expect(await page.content()).not.toContain('In the sales stock');
});
