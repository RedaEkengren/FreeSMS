import { test, expect, Page } from '@playwright/test';
import { tech, desk, owner, signIn, signOut, nameCustomer, getApproved } from './helpers';

// What a technician sees is the work, the car, the parts and the time.
// Anything more is opened by whoever runs the shop, with a reason: a field
// for every technician, or for one person until a day. The technician's job
// page changes with it, and goes back when it is closed again.

const name = 'Tekla Tystlåten';

async function asTech(page: Page, job: string) {
  await signOut(page);
  await signIn(page, tech);
  await page.goto(job);
  await expect(page.getByText('Kamrem').first()).toBeVisible();
  return (await page.locator('main').innerText());
}

async function asOwner(page: Page) {
  await signOut(page);
  await signIn(page, owner);
  await page.goto('/shop');
  await page.getByRole('link', { name: 'What technicians see' }).click();
  await expect(page.getByRole('heading', { name: 'What technicians see' })).toBeVisible();
}

const prices = 'Price of each line, and the total';
const customer = "Customer's name, on their own jobs";

test('a technician sees a price or a name only once the owner has opened it, with a reason', async ({ page }) => {
  test.setTimeout(120_000);
  // A priced, approved job with a named customer, and the technician on it.
  await signIn(page, desk);
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', 'TKV' + String(Math.floor(Math.random() * 900 + 100)));
  await page.fill('[name=complaint]', 'Kamrem');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  const job = page.url();
  await nameCustomer(page, name);
  await page.fill('input[form=add-line][name=description]', 'Kamrem');
  await page.fill('input[form=add-line][name=unit_price]', '7770');
  await page.locator('button[form=add-line]').click();
  await expect(page.locator('table.lines-table tbody tr', { hasText: 'Kamrem' })).toBeVisible();
  await getApproved(page);
  // The job is put on the technician: a customer's name is only ever shown
  // on a technician's own jobs.
  await page.goto(job);
  const staff = page.locator('form[action$="/staff"]:has(input[name=action][value=add])');
  await staff.locator('select[name=user_id]').selectOption({ label: tech.name });
  await staff.getByRole('button', { name: 'Put on the job' }).click();
  // A second job for the same customer, which nobody is on.
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', 'TKW' + String(Math.floor(Math.random() * 900 + 100)));
  await page.fill('[name=complaint]', 'Kamrem');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  const other = page.url();
  await nameCustomer(page, name);
  await signOut(page);
  await signIn(page, tech);
  await page.goto(job);
  await page.getByRole('button', { name: 'Start work' }).click();

  // As the shop starts: the work, and neither who nor how much.
  let seen = await asTech(page, job);
  expect(seen).not.toContain(name);
  expect(seen).not.toMatch(/7[,\s ]?770/);

  // The owner opens the prices for every technician, and says why.
  await asOwner(page);
  const field = (label: string) => page.locator('h2:has-text("For every technician") + ul.lines > li', { hasText: label });
  await expect(field(prices).locator('.tag')).toHaveText('hidden');
  await field(prices).locator('input[name=reason]').fill('De ska kunna svara kunden på plats');
  await field(prices).getByRole('button', { name: 'Show it' }).click();
  await expect(field(prices).locator('.tag')).toHaveText('shown');
  await expect(field(prices)).toContainText(owner.name);
  await expect(field(prices)).toContainText('De ska kunna svara kunden på plats');

  seen = await asTech(page, job);
  expect(seen).toMatch(/7[,\s ]?770/);
  expect(seen).not.toContain(name);

  // The customer's name, for one technician, until a day.
  await asOwner(page);
  const grant = page.locator('form[action="/technicians/exceptions"]');
  await grant.locator('select[name=user_id]').selectOption({ label: tech.name });
  await grant.locator('select[name=field]').selectOption({ label: customer });
  await grant.locator('input[name=reason]').fill('Ringer kunden själv om kamremmen');
  const until = new Date(Date.now() + 14 * 86400000).toISOString().slice(0, 10);
  await grant.locator('input[name=until]').fill(until);
  await grant.getByRole('button', { name: 'Open it for them' }).click();
  const exception = page.locator('h2:has-text("For one person") + ul.lines > li', { hasText: tech.name });
  await expect(exception).toContainText(customer);
  await expect(exception.locator('.tag')).toContainText('until');

  seen = await asTech(page, job);
  expect(seen).toContain(name);
  // On their own job, and not on the one they are not on.
  await page.goto(other);
  await expect(page.getByText('Kamrem').first()).toBeVisible();
  expect(await page.locator('main').innerText()).not.toContain(name);

  // Closed again, each with a reason, and the page is as it was.
  await asOwner(page);
  await exception.locator('input[name=reason]').fill('Jobbet är klart');
  await exception.getByRole('button', { name: 'End it' }).click();
  await expect(exception).toHaveCount(0);
  await field(prices).locator('input[name=reason]').fill('Försöket är över');
  await field(prices).getByRole('button', { name: 'Hide it' }).click();
  await expect(field(prices).locator('.tag')).toHaveText('hidden');

  seen = await asTech(page, job);
  expect(seen).not.toContain(name);
  expect(seen).not.toMatch(/7[,\s ]?770/);
});
