import { test, expect } from '@playwright/test';
import { owner, signIn, shopClock } from './helpers';

// A congestion tax charge reaches the shop as the vehicle's owner. Which
// rental had the car is read from the registration and the handovers; right
// at a handover a person chooses, and the charge then lands on that rental
// as a charge to confirm. Runs after 47, which returned the trailer TLT 001.

test('a congestion tax charge is passed on to the rental that had the car', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/rental/fines');
  await page.locator('select[name=kind]').first().selectOption('congestion_tax');
  await page.locator('form[action="/rental/fines"] input[name=registration]').fill('TLT 001');
  await page.locator('form[action="/rental/fines"] input[name=when]').fill(await shopClock(page, 2));
  await page.locator('form[action="/rental/fines"] input[name=amount]').fill('45');
  await page.locator('form[action="/rental/fines"] input[name=issuer]').fill('Transportstyrelsen');
  await page.locator('form[action="/rental/fines"] input[name=reference]').fill('TS-4711');
  await page.getByRole('button', { name: 'Record the charge' }).click();

  // The time is at a handover, so matching does not decide: a person does.
  const row = page.locator('li:has-text("TS-4711")');
  await expect(row).toBeVisible();
  await row.getByRole('button', { name: 'Pass it to the rental' }).click();
  await expect(row.getByText('passed to the rental')).toBeVisible();
  await row.getByRole('link', { name: 'passed to the rental' }).click();
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}/);
});
