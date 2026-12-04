import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { dealerOn } from './dealer';

// Before a bid is made on a car, the most that can be paid is worked out
// from what it should sell for, what it will cost to get ready and to keep,
// and the margin wanted -- under ordinary VAT and under the margin scheme,
// which give different answers. A change is a new version, and the bid is
// recorded on the version it was made on.

test('the most to pay for a car is worked out both ways, and the bid is kept on its version', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  const plate = 'KLK' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/calculations/new');
  const form = page.locator('form[action="/cars/calculations"]');
  await form.locator('input[name=registration]').fill(plate);
  await form.locator('input[name=sale]').fill('150000');
  await form.locator('select[name=seller_type]').selectOption('private');
  await form.locator('input[name=cost_reconditioning]').fill('5000');
  await form.locator('input[name=days]').fill('30');
  await form.locator('input[name=per_day]').fill('100');
  await form.locator('input[name=margin]').fill('15000');
  await form.getByRole('button', { name: 'Work it out' }).click();

  // 150 000 with VAT is 120 000 before it; less 5 000, 3 000 and 15 000.
  const ordinary = page.locator('ul.lines li', { hasText: 'Most to pay, ordinary VAT' });
  await expect(ordinary.locator('strong')).toContainText(/SEK\s97,000\.00/);
  // Under the margin scheme VAT is on the margin alone, so more can be paid.
  const scheme = page.locator('ul.lines li', { hasText: 'Most to pay, margin scheme' });
  await expect(scheme.locator('strong')).toContainText(/SEK\s121,250\.00/);
  await expect(page.getByText('Version 1 of 1')).toBeVisible();

  // The valet turns out dearer: a new version, and the first one is kept.
  await form.locator('input[name=cost_reconditioning]').fill('9000');
  await form.getByRole('button', { name: 'Work it out' }).click();
  await expect(page.getByText('Version 2 of 2')).toBeVisible();
  await expect(ordinary.locator('strong')).toContainText(/SEK\s93,000\.00/);

  // The bid is recorded on the version it was made on.
  await page.locator('form[action$="/accept"] input[name=bid]').fill('90000');
  await page.getByRole('button', { name: 'Record the bid on this version' }).click();
  await expect(page.getByText(/Bid SEK\s90,000\.00 on this version/)).toBeVisible();
});
