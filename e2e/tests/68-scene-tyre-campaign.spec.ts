import { test, expect } from '@playwright/test';
import { owner, signIn } from './helpers';

// When the season turns, every customer with a set in storage is written to
// once, with their own sets named in the message. The page shows who would
// be reached before anything is sent, and a second run reaches nobody twice.
// Runs after 61, which put a winter set in storage.

test('a seasonal message reaches each customer with a stored set once', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/tyres/campaigns');
  const name = 'Vinterbyte ' + String(Math.floor(Math.random() * 9000 + 1000));
  const form = page.locator('form[action="/tyres/campaigns"]');
  await form.locator('input[name=name]').fill(name);
  await form.locator('select[name=season]').selectOption('winter');
  await form.locator('textarea[name=body]').fill('Dags för vinterdäck. Hos oss ligger: {sets}. Boka tid!');
  await form.getByRole('button', { name: 'Make the campaign' }).click();
  await expect(page.getByRole('heading', { name })).toBeVisible();

  // Before anything is sent: who it would reach, and what they would read.
  const summary = page.locator('p.waiting', { hasText: 'Today this campaign would reach' });
  const numbers = async () => ((await summary.innerText()).match(/\d+/g) ?? []).map(Number);
  const [reach] = await numbers();
  expect(reach).toBeGreaterThan(0);
  const first = page.locator('ul.lines li').first();
  await expect(first).toContainText('Nokian Hakkapeliitta');
  await expect(first).toContainText('Dags för vinterdäck. Hos oss ligger:');
  await expect(first).not.toContainText('{sets}');

  // Queued: the same customers are not reached again.
  await page.getByRole('button', { name: 'Queue the messages' }).click();
  await expect(page.getByRole('heading', { name })).toBeVisible();
  const [after, , , queued] = await numbers();
  expect(after).toBe(0);
  expect(queued).toBe(reach);
  await expect(page.getByRole('button', { name: 'Queue the messages' })).toHaveCount(0);
});
