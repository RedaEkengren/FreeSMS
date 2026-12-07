import { test, expect } from '@playwright/test';
import { owner, tech, desk, signIn, signOut } from './helpers';

// What each unit earned, by month: the rent on its invoices before VAT, by
// unit and by category, for whoever runs the shop. Runs after 59, which
// rented the trailer S1 out and invoiced it. And on the owner's start page:
// how many units stand still right now, counted only while they do.

test('the rental figures show what each unit earned, to whoever runs the shop', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/rental/figures');
  await expect(page.getByRole('heading', { name: 'Rental figures' })).toBeVisible();

  // The trailer: 1 000 kronor invoiced with VAT is 800 of revenue.
  const unit = page.locator('tbody tr', { has: page.locator('th', { hasText: /^S1$/ }) });
  await expect(unit).toContainText(/SEK\s800\.00/);
  // And the same on its category's row.
  const category = page.locator('tbody tr', { has: page.locator('th', { hasText: /^Släp$/ }) });
  await expect(category).toContainText(/SEK\s800\.00/);
  // What is not rental revenue is said on the page.
  await expect(page.getByText(/damage compensation and deposits are not rental revenue/)).toBeVisible();
  await signOut(page);

  // A technician has no such page.
  await signIn(page, tech);
  const res = await page.goto('/rental/figures');
  expect(res?.status()).not.toBe(200);
  expect(await page.content()).not.toMatch(/SEK\s800\.00/);
});

test('the start page tells the owner how many rental units stand still now, and only while they do', async ({ page }) => {
  const card = /rental units? off the road now, for the workshop or a service/;
  // How many the card says, 0 when it is not there: another unit of the
  // fleet may be in for a job or a service already.
  const still = async () => {
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'What to do now' }).or(page.locator('#live-home'))).not.toHaveCount(0);
    const shown = page.locator('section.home-business li.figure', { hasText: card });
    return (await shown.count()) ? parseInt(await shown.innerText(), 10) : 0;
  };
  await signIn(page, owner);
  const before = await still();
  await signOut(page);

  // The front desk takes the trailer in for a job. That holds it.
  await signIn(page, desk);
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', 'SLP 001');
  await page.fill('[name=complaint]', 'Baklyktan lyser inte');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  const job = page.url();
  // The front desk does not run the shop, and is not shown the figure.
  await page.goto('/');
  await expect(page.locator('#live-home')).toHaveCount(1);
  await expect(page.getByText(card)).toHaveCount(0);
  await signOut(page);

  // The owner is: one unit more, with the way to the figures.
  await signIn(page, owner);
  expect(await still()).toBe(before + 1);
  const shown = page.locator('section.home-business').getByRole('link', { name: card });
  await expect(shown).toHaveText(new RegExp(`^${before + 1} rental units? off the road now, for the workshop or a service$`));
  await shown.click();
  await expect(page).toHaveURL(/\/rental\/figures/);
  await expect(page.getByRole('heading', { name: 'Rental figures' })).toBeVisible();

  // The job is cancelled, nothing having been done: the trailer is free
  // again and no longer counted.
  await page.goto(job);
  await page.getByRole('button', { name: 'Cancel it' }).click();
  await expect(page.getByText('Cancelled').first()).toBeVisible();
  expect(await still()).toBe(before);
});
