import { test, expect, Page } from '@playwright/test';
import { desk, signIn } from './helpers';

// The shop's own times: an operation is stored once with the hours it
// takes, for every car of a make or narrowed to a model. A job on a car it
// fits is offered it, the narrower time wins and the page says what it
// matched on, and one press makes it a labour line at the shop's rate.

async function jobFor(page: Page, plate: string, make: string, model: string): Promise<string> {
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=make]', make);
  await page.fill('input[name=model]', model);
  await page.fill('[name=complaint]', 'Kamremsbyte');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  return page.url();
}

test('a stored time is offered on the cars it fits and becomes a line at the shop rate', async ({ page }) => {
  const n = String(Math.floor(Math.random() * 900 + 100));
  const make = 'Tidsbil' + n; // a make no other test's car has, so the times fit only here
  const op = 'Byta kamrem ' + n;

  await signIn(page, desk);
  await page.goto('/labour');
  await expect(page.getByRole('heading', { name: 'Time library' })).toBeVisible();
  const rate = page.locator('form[action="/labour/rate"] input[name=rate]');
  const rateBefore = await rate.inputValue();
  await rate.fill('1200');
  await page.getByRole('button', { name: 'Save the rate' }).click();

  // The same operation twice: every car of the make, written the way a
  // Swedish mechanic writes three and a half, and the one model that takes longer.
  const add = page.locator('form[action="/labour"]');
  await add.locator('input[name=operation]').fill(op);
  await add.locator('input[name=hours]').fill('3,5');
  await add.locator('input[name=make]').fill(make);
  await add.getByRole('button', { name: 'Store it' }).click();
  await add.locator('input[name=operation]').fill(op);
  await add.locator('input[name=hours]').fill('4,5');
  await add.locator('input[name=make]').fill(make);
  await add.locator('input[name=model]').fill('Kombi');
  await add.locator('input[name=note]').fill('Motorfästet måste lossas');
  await add.getByRole('button', { name: 'Store it' }).click();
  const stored = page.locator('ul.lines li', { hasText: op });
  await expect(stored).toHaveCount(2);
  await expect(stored.filter({ hasText: 'Kombi' })).toContainText(/4\.50? h/);
  await expect(stored.filter({ hasText: 'Kombi' })).toContainText('Motorfästet måste lossas');

  // A job on the model: the narrower time is the one offered, once, and the
  // page says what it matched on.
  await jobFor(page, 'TID' + n, make, 'Kombi');
  const offered = page.locator('form.pick', { hasText: op });
  await expect(offered).toHaveCount(1);
  await expect(offered.locator('.tag')).toHaveText(/^4\.50? h$/);
  await expect(offered).toContainText('matched on');
  await expect(offered).toContainText('Kombi');

  // One press: a labour line of four and a half hours at the shop's rate.
  await offered.getByRole('button', { name: 'Add', exact: true }).click();
  const line = page.locator('table.lines-table tbody tr', { hasText: op });
  await expect(line).toBeVisible();
  await expect(line).toContainText('4.5');
  await expect(line).toContainText(/1,200\.00/);
  await expect(line).toContainText(/5,400\.00/);

  // Another model of the same make gets the wider time.
  await jobFor(page, 'TIE' + n, make, 'Sedan');
  await expect(offered).toHaveCount(1);
  await expect(offered.locator('.tag')).toHaveText(/^3\.50? h$/);

  // A car of another make is offered neither.
  await jobFor(page, 'TIF' + n, 'Annat' + n, 'Kombi');
  await expect(page.locator('form.pick', { hasText: op })).toHaveCount(0);

  // The rate as it was, for whoever comes next.
  await page.goto('/labour');
  await rate.fill(rateBefore);
  await page.getByRole('button', { name: 'Save the rate' }).click();
});
