import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { carForSale, dealerOn, day } from './dealer';

// Everything about one stock car is on its card: where it is damaged, where
// its keys are and who has them, and its service history. Each is a row
// with a date, so the card answers "what happened" and not only "what now".

test('a stock car keeps its damage, its keys and its service book on one card', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'KRT', '60000');

  // A scratch is recorded, and later repaired: the row stays, with its date.
  const damage = page.locator('form[action$="/card/damage"]');
  await damage.locator('select[name=zone]').selectOption('left');
  await damage.locator('input[name=description]').fill('Repa på vänster bakdörr');
  await damage.locator('select[name=severity]').selectOption('cosmetic');
  await damage.getByRole('button', { name: 'Record the damage' }).click();
  const scratch = page.locator('div.row', { hasText: 'Repa på vänster bakdörr' });
  await expect(scratch).toBeVisible();
  await scratch.getByRole('button', { name: 'Repaired today' }).click();
  await expect(page.locator('div.row', { hasText: 'Repa på vänster bakdörr' })).toContainText(/Repaired \d/);

  // A key is added, goes out with a named person, and comes back.
  const key = page.locator('form[action$="/card/key"]');
  await key.locator('select[name=kind]').selectOption('remote');
  await key.locator('input[name=label]').fill('Nyckel 1');
  await key.getByRole('button', { name: 'Add a key' }).click();
  const row = page.locator('div.row', { hasText: 'Nyckel 1' });
  await expect(row).toContainText('Here');
  const move = page.locator('form[action$="/card/key-move"]');
  await move.locator('select[name=move]').selectOption('out');
  await move.locator('input[name=holder]').fill('Rolf Rekondare');
  await move.getByRole('button', { name: 'Record it' }).click();
  await expect(page.locator('div.row', { hasText: 'Nyckel 1' })).toContainText('With Rolf Rekondare');
  await page.locator('form[action$="/card/key-move"] select[name=move]').selectOption('back');
  await page.locator('form[action$="/card/key-move"]').getByRole('button', { name: 'Record it' }).click();
  await expect(page.locator('div.row', { hasText: 'Nyckel 1' })).toContainText('Here');

  // The service book gets an entry with its odometer reading.
  const service = page.locator('form[action$="/card/service"]');
  await service.locator('input[name=on]').fill(day(-30));
  await service.locator('input[name=km]').fill('63500');
  await service.locator('input[name=done_by]').fill('Märkesverkstaden');
  await service.locator('input[name=what_done]').fill('Service med oljebyte');
  await service.getByRole('button', { name: 'Add to the service book' }).click();
  await expect(page.getByText(/Märkesverkstaden · Service med oljebyte/)).toBeVisible();
  await expect(page.getByRole('heading', { name: plate })).toBeVisible();
});
