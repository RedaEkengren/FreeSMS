import { test, expect } from '@playwright/test';
import { owner, signIn, nameCustomer, shopClock } from './helpers';

// A workshop customer is lent a car from the rental fleet: the job is
// promised for a day, the front desk lends a unit under a price plan, and the
// job then says the courtesy car is out until the promise. When the promise
// moves later, the job says the loan falls short and the desk extends it.

test('a customer whose car is in the workshop is lent a car from the rental fleet', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', 'LAN' + String(Math.floor(Math.random() * 900 + 100)));
  await page.fill('[name=complaint]', 'Kopplingen slirar');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  const job = page.url();
  await nameCustomer(page, 'Lena Lånebil');
  await page.fill('input[name=promised_at]', await shopClock(page, 60 * 30));
  await page.getByRole('button', { name: 'Save the promise' }).click();

  await expect(page.getByText('Courtesy car')).toHaveCount(0);
  await page.goto(job);
  await page.getByText('Lend a car', { exact: true }).click();
  await page.getByRole('button', { name: 'Lend the car' }).click();
  await expect(page.locator('.courtesy').getByText('Courtesy car')).toBeVisible();
  await expect(page.locator('.courtesy').getByText(/V1/)).toBeVisible();
  await expect(page.getByText('The job is promised later than the loan runs.')).toHaveCount(0);
  const until = await page.locator('.courtesy').innerText();

  // The job takes a day longer than promised. The loan no longer covers it,
  // the job says so, and one press makes the loan run until the new promise.
  await page.fill('input[name=promised_at]', await shopClock(page, 60 * 54));
  await page.getByRole('button', { name: 'Save the promise' }).click();
  await page.goto(job);
  await expect(page.locator('.courtesy')).toContainText('The job is promised later than the loan runs.');
  await page.getByRole('button', { name: 'Extend the loan' }).click();
  await expect(page).toHaveURL(job);
  await expect(page.locator('.courtesy').getByText('Courtesy car')).toBeVisible();
  await expect(page.getByText('The job is promised later than the loan runs.')).toHaveCount(0);
  expect(await page.locator('.courtesy').innerText()).not.toBe(until);
});
