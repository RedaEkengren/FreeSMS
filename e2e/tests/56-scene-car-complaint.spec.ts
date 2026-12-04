import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { carForSale, dealerOn, soldAndDelivered } from './dealer';

// A buyer comes back with a fault. The complaint is recorded on the deal,
// the page says where it falls against the delivery date, and each step
// taken is a row with who took it.

test('a complaint after delivery is recorded on the deal with where it stands in time', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'RKL', '70000');
  const deal = await soldAndDelivered(page, plate, 'Kim Köpare', '95000');

  await page.goto(deal);
  await expect(page.getByText(/A defect is presumed to have been there at delivery until/)).toBeVisible();
  const add = page.locator('form[action$="/complaints"]');
  await add.locator('select[name=channel]').selectOption('phone');
  await add.locator('textarea[name=description]').fill('Kopplingen slirar');
  await add.getByRole('button', { name: 'Record the complaint' }).click();

  const complaint = page.locator('section.callout', { hasText: 'Kopplingen slirar' });
  await expect(complaint.getByText('Complaint 1')).toBeVisible();
  await expect(complaint.getByText('Received within the two years in which a defect is presumed to have been there at delivery.')).toBeVisible();

  // A step is taken: the remedy is a repair.
  const step = complaint.locator('form');
  await step.locator('select[name=remedy]').selectOption('repair');
  await step.locator('input[name=note]').fill('Bokad för byte av koppling');
  await step.getByRole('button', { name: 'Record the step' }).click();
  await expect(page.locator('section.callout', { hasText: 'Kopplingen slirar' }).getByText(/Bokad för byte av koppling/)).toBeVisible();
});
