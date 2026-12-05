import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';
import { dealerOn, day } from './dealer';

// Every car being made ready on one page: the step it stands in, how long
// it has stood there, how far through its plan it is and how long since it
// was bought -- and, from the steps already finished, how long each kind of
// step takes.

test('the cars being made ready are on one page, each in its step', async ({ page }) => {
  await signIn(page, owner);
  await dealerOn(page);

  const plate = 'PIP' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/cars/stock/new');
  await page.fill('input[name=registration]', plate);
  await page.fill('input[name=odometer]', '77000');
  await page.fill('input[name=seller_name]', 'Sven Säljare');
  await page.locator('select[name=seller_type]').selectOption('private');
  await page.fill('input[name=purchased_on]', day());
  await page.fill('input[name=price]', '45000');
  await page.getByRole('button', { name: 'Record the purchase' }).click();
  await page.goto('/cars/stock');
  await page.locator('ul.lines li', { hasText: plate }).getByRole('link').first().click();

  // The plan is started, its first step finished and the second begun.
  await page.getByRole('button', { name: 'Start a plan' }).click();
  const first = page.locator('ul.lines li', { hasText: '1. Intake check' });
  await first.getByRole('button', { name: 'Start', exact: true }).click();
  await first.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(first.locator('.tag.ok')).toBeVisible();
  const second = page.locator('ul.lines li', { hasText: '2. Workshop' });
  await second.getByRole('button', { name: 'Start', exact: true }).click();
  await expect(second.getByRole('button', { name: 'Done', exact: true })).toBeVisible();

  // On the one page: the car, in the step it stands in.
  await page.goto('/cars/pipeline');
  await expect(page.getByRole('heading', { name: 'Cars being made ready' })).toBeVisible();
  const row = page.locator('ul.lines li', { hasText: plate });
  await expect(row).toContainText('Workshop');
  await expect(row).toContainText('1 of 5 steps done');
  await expect(row).toContainText('0 days in this step');
  // Counted from the purchase day in the shop's own calendar, which the test
  // machine's clock may be a day off from.
  await expect(row).toContainText(/[01] days? since it was bought/);

  // And what the finished steps say about how long a step takes.
  const stats = page.locator('h2:has-text("How long the steps take") ~ ul.lines').first();
  await expect(stats.locator('li', { hasText: 'Intake check' })).toContainText('days on average');

  // The row leads to the car.
  await row.getByRole('link').click();
  await expect(page.getByRole('heading', { name: plate })).toBeVisible();
});
