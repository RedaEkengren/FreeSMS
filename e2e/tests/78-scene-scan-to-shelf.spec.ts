import { test, expect, Page } from '@playwright/test';
import { desk, owner, signIn, signOut } from './helpers';

// Putting a set on its shelf with a scanner: every place and every set has a
// label, the scanner types what it reads, and two scans -- the set, then the
// place -- put the set there. A place that is full says so, and a label the
// shop does not know is refused.

async function takeIn(page: Page, brand: string) {
  await page.goto('/customers');
  await page.locator('a[href^="/customers/"]').first().click();
  await page.getByRole('link', { name: 'Tyre sets' }).click();
  const take = page.locator('form[action$="/tyres"]');
  await take.locator('select[name=season]').selectOption('winter_studded');
  await take.locator('input[name=brand]').fill(brand);
  await take.locator('input[name=model]').fill('Dubb');
  await take.locator('input[name=front]').fill('195/65R15 91T');
  await take.locator('select[name=rims]').selectOption('steel');
  await take.getByRole('button', { name: 'Take the set in' }).click();
  await expect(page.getByRole('heading', { name: new RegExp(brand) })).toBeVisible();
}

// What a scanner would type for the label with that name: the text printed
// under its bars.
async function codeOf(page: Page, name: string): Promise<string> {
  const label = page.locator('div.label', { has: page.locator('strong', { hasText: name }) });
  await expect(label).toHaveCount(1);
  return (await label.locator('> div').last().innerText()).trim();
}

async function scan(page: Page, code: string, button: string) {
  await page.locator('form[action="/storage/scan"] input[name=code]').fill(code);
  await page.getByRole('button', { name: button }).click();
}

test('two scans put a set on its shelf, and a full shelf says so', async ({ page }) => {
  const n = String(Math.floor(Math.random() * 900 + 100));
  const shelf = 'Hall B · Fack ' + n;
  await signIn(page, owner);
  await page.goto('/storage');
  await page.locator('form[action="/storage"] input[name=name]').fill(shelf);
  await page.locator('form[action="/storage"] input[name=capacity]').fill('1');
  await page.getByRole('button', { name: 'Make the place' }).click();
  await expect(page.locator('ul.lines li', { hasText: shelf })).toContainText('1 of 1 places free');
  await signOut(page);

  await signIn(page, desk);
  await takeIn(page, 'Skanna' + n);
  await takeIn(page, 'Trångt' + n);

  // A label for the place and one for each set, with bars and the same code
  // in letters.
  await page.goto('/storage');
  await page.getByRole('link', { name: 'Print the labels' }).click();
  await expect(page.getByRole('heading', { name: 'Storage labels' })).toBeVisible();
  const placeCode = await codeOf(page, shelf);
  const setCode = await codeOf(page, 'Skanna' + n);
  const otherCode = await codeOf(page, 'Trångt' + n);
  expect(placeCode).not.toBe('');
  expect(setCode).not.toBe(placeCode);
  await expect(page.locator('div.label', { has: page.locator('strong', { hasText: shelf }) }).locator('svg')).toBeVisible();

  // The set's label, then the place's.
  await page.goto('/storage');
  await page.getByRole('link', { name: 'Scan to place' }).click();
  await expect(page.getByText("Scan the set's label.")).toBeVisible();
  await scan(page, setCode, 'Find it');
  await expect(page.getByText(`Now scan the place for Skanna${n} Dubb.`)).toBeVisible();
  await scan(page, placeCode, 'Place it');
  await expect(page.locator('.tag.pass', { hasText: 'placed' })).toBeVisible();
  // And it is ready for the next set at once.
  await expect(page.getByText("Scan the set's label.")).toBeVisible();

  // The shelf holds it, and has no room left.
  await page.goto('/storage');
  const place = page.locator('ul.lines li', { hasText: shelf });
  await expect(place).toContainText('0 of 1 places free');
  await expect(place.getByRole('link', { name: new RegExp('Skanna' + n) })).toBeVisible();

  // A second set scanned onto the full shelf is refused, and stays where it was.
  await page.goto('/storage/scan');
  await scan(page, otherCode, 'Find it');
  await scan(page, placeCode, 'Place it');
  await expect(page.getByText(/that place is full/i)).toBeVisible();
  await page.goto('/storage');
  await expect(place).toContainText('0 of 1 places free');
  await expect(place.getByRole('link', { name: new RegExp('Trångt' + n) })).toHaveCount(0);

  // A label from somewhere else is not this shop's.
  await page.goto('/storage/scan');
  await scan(page, 'XX-0000-NOT-OURS', 'Find it');
  await expect(page.getByText('Nothing in this shop has that label.')).toBeVisible();
});
