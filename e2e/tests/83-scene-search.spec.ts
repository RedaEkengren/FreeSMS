import { test, expect, Page } from '@playwright/test';
import { tech, desk, signIn, signOut, nameCustomer } from './helpers';

// One search box. A whole plate goes straight to the car; a part of a job's
// number, or a name, gives a list that says what each result matched on.
// A technician's box does not ask for a name, and a name typed into it
// finds nothing: not the customer, and not their cars.

const surname = 'Sökström' + Math.floor(Math.random() * 9000 + 1000);
const name = 'Sixten ' + surname;
const digits = () => String(Math.floor(Math.random() * 900 + 100));
const first = 'SQK' + digits();
const second = 'SQL' + digits();

// The second job is for the customer who is already there: found by name
// and used, not typed in again.
async function open(page: Page, plate: string, known = false) {
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('[name=complaint]', 'Oljud fram');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  if (!known) return nameCustomer(page, name);
  const job = page.url();
  await page.getByRole('link', { name: 'Say who is paying' }).click();
  await page.fill('input[name=q]', surname);
  const pick = page.locator('form.pick', { hasText: name });
  await expect(pick).toHaveCount(1);
  await pick.getByRole('button', { name: 'Use', exact: true }).click();
  await expect(page).toHaveURL(job);
}

async function look(page: Page, q: string) {
  await page.goto('/search');
  await page.fill('input[name=q]', q);
  await page.getByRole('button', { name: 'Look' }).click();
}

test('one search box finds a car, a job and a customer, and for a technician never a name', async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page, desk);
  await open(page, first);
  const job = page.url();
  const number = (await page.locator('h1 .tag, .tag', { hasText: /^#\d+$/ }).first().innerText()).trim();
  await open(page, second, true);

  // The front desk may look for a name, and the box says so.
  await page.goto('/search');
  await expect(page.locator('form[action="/search"] label')).toContainText('Registration, chassis number or a name');

  // A whole plate is the car: no list to choose from.
  await look(page, first);
  await expect(page).toHaveURL(/\/vehicles\/[0-9a-f-]{36}$/);
  await expect(page.locator('main')).toContainText(first);
  const car = page.url();
  // Typed the way it is said aloud, with a space and in small letters.
  await look(page, first.slice(0, 3).toLowerCase() + ' ' + first.slice(3));
  await expect(page).toHaveURL(car);

  // A name is a list: the customer, and each of their cars, with what
  // matched and where the car is active.
  await look(page, surname);
  await expect(page).toHaveURL(/\/search\?q=/);
  const hit = (text: string) => page.locator('a.card', { hasText: text });
  await expect(hit(name).filter({ has: page.locator('.tag', { hasText: /^customer$/ }) })).toHaveCount(1);
  for (const plate of [first, second]) {
    await expect(hit(plate).locator('.tag', { hasText: /^owner$/ })).toBeVisible();
    await expect(hit(plate).locator('.tag.running')).toHaveText('Workshop');
  }
  await hit(name).filter({ has: page.locator('.tag', { hasText: /^customer$/ }) }).click();
  await expect(page).toHaveURL(/\/customers\/[0-9a-f-]{36}$/);

  // What nothing matches says so, with what was typed.
  await look(page, 'ZZZ000');
  await expect(page.locator('p.empty')).toHaveText('Nothing matched “ZZZ000”.');

  // The technician: the box does not ask for a name.
  await signOut(page);
  await signIn(page, tech);
  await page.goto('/search');
  const label = page.locator('form[action="/search"] label');
  await expect(label).toContainText('Registration, chassis number');
  await expect(label).not.toContainText('name');
  // The plate finds the car...
  await look(page, first);
  await expect(page).toHaveURL(car);
  // ...a job's number finds the job...
  await look(page, number);
  await expect(page).toHaveURL(job);
  // ...and the name finds nothing: no customer, and no car through its owner.
  await look(page, surname);
  await expect(page.locator('p.empty')).toHaveText(`Nothing matched “${surname}”.`);
  await expect(page.locator('a.card')).toHaveCount(0);
  await look(page, name);
  await expect(page.locator('p.empty')).toBeVisible();
  await expect(page.locator('a.card')).toHaveCount(0);
});
