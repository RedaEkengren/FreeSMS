import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';

// A car bought for resale is got ready step by step: the plan starts from the
// shop's usual steps, a step is started and finished, what it cost is entered
// against the car, and the car is put up for sale.

const p = (n: number) => String(n).padStart(2, '0');
const today = () => { const d = new Date(); return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`; };

test('a car is got ready step by step and what it cost is on the car', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }

  const plate = 'REK' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '98000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption({ index: 1 });
  await page.fill('input[name=purchased_on]', today());
  await page.fill('input[name=price]', '60000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();

  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();
  await expect(page.getByRole('heading', { name: plate })).toBeVisible();
  await expect(page.getByText('In preparation').first()).toBeVisible();

  // The plan starts from the shop's usual steps.
  await page.getByRole('button', { name: 'Start a plan' }).click();
  const step = page.locator('ul.lines li', { hasText: '1. Intake check' });
  await expect(step).toBeVisible();
  await expect(page.locator('ul.lines li', { hasText: '3. Valet' })).toBeVisible();

  // One step is started and finished, and what it cost is entered.
  await step.getByRole('button', { name: 'Start', exact: true }).click();
  await step.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(step.locator('.tag.ok')).toBeVisible();
  const cost = step.locator('form[action$="/recon/cost"]');
  await cost.locator('input[name=net]').fill('1200');
  await cost.locator('input[name=incurred_on]').fill(today());
  await cost.getByRole('button', { name: 'Enter the cost' }).click();
  await expect(step.getByText(/Cost SEK\s1,200\.00/)).toBeVisible();

  // The cost is on the car, beside what it was bought for.
  const costs = page.locator('section', { has: page.getByRole('heading', { name: 'Costs' }) });
  await expect(costs.getByText(/1,200\.00/).first()).toBeVisible();

  // Ready: the car is put up for sale.
  await page.locator('form[action$="/move"]:has(input[value=for_sale])').getByRole('button').click();
  await expect(page.locator('p.waiting .tag', { hasText: 'For sale' })).toBeVisible();
});
