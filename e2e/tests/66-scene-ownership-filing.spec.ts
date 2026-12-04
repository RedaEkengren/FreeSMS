import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { carForSale, dealerOn, soldAndDelivered } from './dealer';

// When a car is delivered, the change of ownership has to be filed. The
// deal keeps where that stands: to file, filed, confirmed with the
// authority's reference -- and never the control number itself.

test('the change of ownership is followed on the deal until it is confirmed', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);
  const plate = await carForSale(page, 'AGB', '70000');
  await soldAndDelivered(page, plate, 'Åke Ägare', '99000');

  const filing = page.locator('section', { has: page.getByRole('heading', { name: 'Change of ownership' }) });
  await expect(filing).toBeVisible();
  await expect(filing).toContainText('Åke Ägare');
  await expect(filing.getByText('File it at Transportstyrelsen with the control number from the registration certificate. The number is not kept here.')).toBeVisible();

  // Filed: the person says they had the control number; it is not typed in.
  await expect(filing.locator('input[type=text][name=control_number], input:not([type])[name=control_number]')).toHaveCount(0);
  await filing.locator('input[name=control_number]').check();
  await filing.getByRole('button', { name: 'Record it filed' }).click();

  // Confirmed, with the authority's reference.
  const after = page.locator('section', { has: page.getByRole('heading', { name: 'Change of ownership' }) });
  await after.locator('input[name=reference]').fill('TS-2026-0042');
  await after.getByRole('button', { name: 'Record it confirmed' }).click();
  const done = page.locator('section', { has: page.getByRole('heading', { name: 'Change of ownership' }) });
  await expect(done).toContainText('TS-2026-0042');
  await expect(done.getByRole('button', { name: 'Record it filed' })).toHaveCount(0);
  await expect(done.getByRole('button', { name: 'Record it confirmed' })).toHaveCount(0);
});
