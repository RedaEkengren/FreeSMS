import { test, expect, Page } from '@playwright/test';
import { desk, owner, signIn, signOut } from './helpers';

// What the shop sells with a tyre change is priced once: balancing per
// tyre, new valves per set. On a job it becomes a line at the price it has
// then. A price changed afterwards, or an extra no longer offered, does not
// reach the line already there.

const n = String(Math.floor(Math.random() * 900 + 100));
const balancing = 'Balansering ' + n;
const valves = 'Nya ventiler ' + n;

async function job(page: Page, plate: string) {
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('[name=complaint]', 'Däckbyte');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  return page.url();
}

async function addExtra(page: Page, jobURL: string, name: string, count: string) {
  await page.goto(jobURL + '/tyres');
  const f = page.locator('form[action$="/tyres/extra"]');
  const value = await f.locator('select[name=extra] option', { hasText: name }).getAttribute('value');
  await f.locator('select[name=extra]').selectOption(value!);
  await f.locator('input[name=count]').fill(count);
  await f.getByRole('button', { name: 'Add it to the job' }).click();
}

const line = (page: Page, name: string) => page.locator('table.lines-table tbody tr', { hasText: name });

test('an extra sold with a tyre change is a line at the price it had when it was added', async ({ page }) => {
  test.setTimeout(90_000);
  // The owner offers two: balancing per tyre, valves per set.
  await signIn(page, owner);
  await page.goto('/tyres/extras');
  const offer = page.locator('form[action="/tyres/extras"]');
  await offer.locator('input[name=name]').fill(balancing);
  await offer.locator('select[name=per]').selectOption('tyre');
  await offer.locator('select[name=kind]').selectOption('labour');
  await offer.locator('input[name=price]').fill('150');
  await offer.getByRole('button', { name: 'Offer it' }).click();
  await offer.locator('input[name=name]').fill(valves);
  await offer.locator('select[name=per]').selectOption('set');
  await offer.locator('select[name=kind]').selectOption('part');
  await offer.locator('input[name=price]').fill('320');
  await offer.getByRole('button', { name: 'Offer it' }).click();
  const listed = (name: string) => page.locator('ul.lines > li', { hasText: name });
  await expect(listed(balancing).locator('.tag').last()).toContainText(/150\.00 per tyre/);
  await expect(listed(valves).locator('.tag').last()).toContainText(/320\.00 per set/);
  await signOut(page);

  // The front desk adds them to a job: four tyres balanced, one set of valves.
  await signIn(page, desk);
  const first = await job(page, 'DXT' + n);
  await addExtra(page, first, balancing, '4');
  await addExtra(page, first, valves, '1');
  await page.goto(first);
  await expect(line(page, balancing)).toContainText(/600\.00/);
  await expect(line(page, valves)).toContainText(/320\.00/);
  await signOut(page);

  // The price goes up, and the valves are no longer offered.
  await signIn(page, owner);
  await page.goto('/tyres/extras');
  await listed(balancing).locator('input[name=price]').fill('200');
  await listed(balancing).getByRole('button', { name: 'Set the price' }).click();
  await expect(listed(balancing).locator('.tag').last()).toContainText(/200\.00 per tyre/);
  await listed(valves).getByRole('button', { name: 'Stop offering' }).click();
  await expect(listed(valves).locator('.tag', { hasText: 'not offered' })).toBeVisible();
  await signOut(page);

  // The job already priced keeps both lines as they were.
  await signIn(page, desk);
  await page.goto(first);
  await expect(line(page, balancing)).toContainText(/600\.00/);
  await expect(line(page, valves)).toContainText(/320\.00/);

  // The next job is offered the new price, and not the valves.
  const second = await job(page, 'DXU' + n);
  await page.goto(second + '/tyres');
  const options = page.locator('form[action$="/tyres/extra"] select[name=extra] option');
  await expect(options.filter({ hasText: balancing })).toContainText(/200\.00 per tyre/);
  await expect(options.filter({ hasText: valves })).toHaveCount(0);
  await addExtra(page, second, balancing, '4');
  await page.goto(second);
  await expect(line(page, balancing)).toContainText(/800\.00/);
});
