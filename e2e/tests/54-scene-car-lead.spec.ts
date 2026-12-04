import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { carForSale, chooseCar, dealerOn } from './dealer';

// Somebody asks about a car. The lead is recorded with the car and how it
// came in, every contact is a row, the next step has a date, and the deal is
// opened from the lead with the buyer already named.

test('a lead is followed from the first call to an open deal', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'LED', '80000');

  await page.goto('/cars/leads');
  const add = 'form[action="/cars/leads"]';
  await page.fill(`${add} input[name=name]`, 'Lena Spekulant');
  await page.fill(`${add} input[name=phone]`, '070-555 01 54');
  await chooseCar(page, add, plate);
  await page.locator(`${add} select[name=channel]`).selectOption('phone');
  await page.fill(`${add} textarea[name=note]`, 'Ringde om bilen, vill se den i veckan');
  await page.getByRole('button', { name: 'Record the lead' }).click();

  // The lead is on the list, with the car and nobody's name on it yet.
  await page.goto('/cars/leads');
  const row = page.locator('ul.lines li', { hasText: 'Lena Spekulant' });
  await expect(row).toContainText(plate);
  await row.getByRole('link').first().click();

  // A contact is a row, and the next step has a date.
  const contact = page.locator('form[action$="/contacts"]');
  await contact.locator('textarea[name=note]').fill('Ringde tillbaka, bokar visning');
  await contact.getByRole('button', { name: 'Record the contact' }).click();
  await expect(page.getByText('Ringde tillbaka, bokar visning')).toBeVisible();
  await page.locator('details', { has: page.locator('form[action$="/next"]') }).locator('summary').click();
  await page.locator('form[action$="/next"] input[name=what]').fill('Visning på lördag');
  await page.getByRole('button', { name: 'Set the next step' }).click();
  await expect(page.getByText('Visning på lördag')).toBeVisible();

  // The deal is opened from the lead: the buyer is already named.
  await page.getByRole('link', { name: 'Open a deal' }).click();
  const open = 'form[action="/cars/deals"]';
  await expect(page.locator(`${open} input[name=name]`)).toHaveValue('Lena Spekulant');
  await page.fill(`${open} input[name=price]`, '99000');
  await page.getByRole('button', { name: 'Open the deal' }).click();
  await expect(page.getByRole('heading', { name: new RegExp('Deal .*' + plate) })).toBeVisible();
  await page.getByRole('link', { name: 'Lead', exact: true }).click();
  await expect(page.getByRole('link', { name: 'The deal' })).toBeVisible();
});
