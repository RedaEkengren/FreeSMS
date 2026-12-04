import { test, expect } from '@playwright/test';
import { owner, tech, signIn, signOut } from './helpers';

// Who had which unit when: the register an authority may ask to see. It is
// read for a stated reason, and shows the booking, when the unit really went
// out and came back, and who rented it. Runs after 59, which rented the
// trailer SLP 001 to Sixten Släpare.

const p = (n: number) => String(n).padStart(2, '0');
const day = (plus: number) => { const d = new Date(Date.now() + plus * 86400000); return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`; };

test('the rental register says who had the unit, and is read only for a stated reason', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/rental/register');
  await expect(page.getByText('Every read is recorded with who read it, when and why.')).toBeVisible();

  // No reason, no read: the form does not go.
  const form = page.locator('form[action="/rental/register"]');
  await form.locator('input[name=from]').fill(day(0));
  await form.locator('input[name=to]').fill(day(60));
  await form.locator('input[name=registration]').fill('SLP 001');
  await form.getByRole('button', { name: 'Read the register' }).click();
  await expect(page.getByRole('heading', { name: 'Rentals' })).toHaveCount(0);

  // With the reason, the rental is there: who, booked when, out and back.
  await form.locator('input[name=purpose]').fill('Polisen frågar vem som hade släpet');
  await form.getByRole('button', { name: 'Read the register' }).click();
  await expect(page.getByRole('heading', { name: 'Rentals' })).toBeVisible();
  const row = page.locator('ul.lines li', { hasText: 'Sixten Släpare' });
  await expect(row).toContainText('SLP 001');
  await expect(row.getByText(/^Booked /)).toBeVisible();
  await expect(row.getByText(/^Out .* back /)).toBeVisible();
  await signOut(page);

  // A technician has no register to read.
  await signIn(page, tech);
  const res = await page.goto('/rental/register');
  expect(res?.status()).not.toBe(200);
  expect(await page.content()).not.toContain('Sixten Släpare');
});
