import { test, expect } from '@playwright/test';
import { tech, desk, signIn, signOut, collectAlerts, pricedJob, getApproved } from './helpers';

// Work held on the phone while there was no connection is sent when there
// is one. If the server then answers "not now" -- a 503, which is what it
// says while another copy of the same request is still being carried out --
// the phone asks again by itself. It used to ask again only at the next
// page load, and the technician was left reading "1 thing is waiting to be
// sent" on the page they stayed on.

test('held work the server cannot take just now is sent again without a reload', async ({ page, context }) => {
  await signIn(page, desk);
  const plate = 'RTY' + String(Math.floor(Math.random() * 900 + 100));
  const job = await pricedJob(page, plate);
  await getApproved(page);
  await signOut(page);
  await signIn(page, tech);
  await page.goto(job);
  await page.getByRole('button', { name: 'Start work' }).click();
  await page.goto(job);
  await expect(page.getByText('Something else needs doing')).toBeVisible();

  // The server is busy the first time the finding arrives.
  let asked = 0;
  await page.route('**/findings', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    asked += 1;
    if (asked === 1) return route.fulfill({ status: 503, headers: { 'Retry-After': '2' }, body: 'that request is still being carried out' });
    return route.continue();
  });

  const alerts = collectAlerts(page);
  await context.setOffline(true);
  const finding = page.locator('form[action$="/findings"]');
  await finding.locator('input[name=note]').fill('Avgasklammer rostig');
  await finding.getByRole('button', { name: 'Tell the front desk' }).click();
  await expect.poll(() => alerts.length).toBe(1);
  await expect(page.locator('#held')).toHaveText('1 thing is waiting to be sent.');
  await page.evaluate(() => { (window as any).__sameDocument = true; });

  // The connection is back, the first attempt is turned away, and it is
  // still held: nothing is lost and nothing is claimed.
  await context.setOffline(false);
  await expect.poll(() => asked).toBe(1);
  await expect(page.locator('#held')).toHaveText('1 thing is waiting to be sent.');

  // A moment later it has gone by itself, on the same page.
  await expect(page.locator('#held')).toBeHidden({ timeout: 10_000 });
  expect(asked).toBe(2);
  expect(await page.evaluate(() => (window as any).__sameDocument)).toBe(true);

  // And it arrived once.
  await page.reload();
  await expect(page.getByText('Avgasklammer rostig')).toHaveCount(1);
});
