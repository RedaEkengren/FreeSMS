import { test, expect } from '@playwright/test';
import { desk, tech, signIn, signOut, pricedJob } from './helpers';

// A question between colleagues stays on the job it is about. The
// technician writes it on the job and mentions the front desk, and the
// front desk finds it waiting for them, with a link straight to the job,
// instead of a note on paper or a message in somebody's own phone.

test('a question on a job reaches the colleague it mentions', async ({ page }) => {
  // A job, taken in by the front desk.
  await signIn(page, desk);
  const plate = 'SAM' + String(Math.floor(Math.random() * 900 + 100));
  const job = await pricedJob(page, plate);
  await signOut(page);

  // The technician asks on the job, and mentions the front desk.
  await signIn(page, tech);
  await page.goto(job);
  const box = page.locator('section.thread');
  await expect(box.getByText('Nothing has been said here yet.')).toBeVisible();
  const question = 'Kunden ville ha tillbaka de gamla skivorna, stämmer det? ' + plate;
  await box.locator('textarea[name=body]').fill(question);
  await box.locator('select[name=mention]').selectOption({ label: desk.name });
  await box.getByRole('button', { name: 'Send' }).click();
  await expect(page.locator('section.thread li > p', { hasText: question })).toBeVisible();
  await expect(page.locator('section.thread').getByText('Mentions: ' + desk.name)).toBeVisible();
  await signOut(page);

  // The front desk finds it waiting, and it leads to the job.
  await signIn(page, desk);
  await page.goto('/mine');
  // This job's mention: another run's may be waiting too.
  const path = new URL(job).pathname;
  const mine = `ul.lines li:has(a[href^="${path}"])`;
  const waiting = page.locator(mine, { hasText: tech.name + ' mentioned you in a conversation' });
  await expect(waiting).toHaveCount(1);
  await waiting.getByRole('link').first().click();
  await expect(page.locator('section.thread li > p', { hasText: question })).toBeVisible();

  // Read, it is no longer waiting.
  await page.goto('/mine');
  await expect(page.locator(mine, { hasText: tech.name + ' mentioned you in a conversation' })).toHaveCount(0);
});
