import { test, expect } from '@playwright/test';
import { tech, desk, signIn, signOut, leave, readIn, collectAlerts, pricedJob, shopLanguage, getApproved } from './helpers';

// The marketing page's first scene, performed against the real product.
// site/src/index.html links this test, and the site generator refuses to
// write the scene if it is missing: a scene shows what this does, in the
// words this reads, or it is not shown.
//
// The people read Swedish, as the scene does, so the words checked here are
// the scene's words.

test.describe.serial('the wifi scene', () => {
  test('the wifi goes down in the pit, and the front desk still hears about it', async ({ page, context, browser }) => {
    // The car is in, priced and approved, and the technician is on it with
    // the clock running.
    await signIn(page, desk);
    const job = await pricedJob(page, 'WIF123');
    await getApproved(page);
    await signOut(page);
    await signIn(page, tech);
    await page.goto(job);
    await page.getByRole('button', { name: 'Start work' }).click();
    await page.getByRole('button', { name: 'Start clock' }).click();

    let phone = page;
    // The front desk's board, open on the counter the whole time.
    const deskCtx = await browser.newContext();
    const board = await deskCtx.newPage();
    try {
      // A Swedish workshop: the sign-in page speaks the workshop's language.
      await shopLanguage(browser, 'sv');
      await readIn(phone, 'sv');
      await signIn(board, desk);
      await readIn(board, 'sv');
      await board.goto('/board');
      const card = board.locator('a.card', { hasText: /WIF\s?123/ });
      await expect(card).toContainText(`${tech.name} jobbar på den`);
      await board.evaluate(() => { (window as any).__notReloaded = true; });
      await phone.goto(job);
      await expect(phone.getByText('Under arbete').first()).toBeVisible();
      await expect(phone.getByRole('button', { name: 'Stoppa klockan' })).toBeVisible();
      await expect(phone.getByRole('heading', { name: 'Lämna över' })).toBeVisible();

      // Something else needs doing, and the wifi does not reach the pit.
      const alerts = collectAlerts(phone);
      await context.setOffline(true);
      const finding = phone.locator('form[action$="/findings"]');
      await expect(finding.getByText('Något mer behöver göras')).toBeVisible();
      await finding.locator('input[name=note]').fill('Bromsbelägg bak nere på 2 mm');
      await finding.getByRole('button', { name: 'Säg till framdisken' }).click();
      await expect.poll(() => alerts.join(' ')).toBe('Ingen anslutning. Det här hålls och skickas när det finns en anslutning.');
      await expect(phone.locator('#held')).toHaveText('1 sak väntar på att skickas.');

      // A locked screen, a closed tab: it waits in the phone -- long enough
      // for the session to run out.
      await phone.close();
      await context.clearCookies();
      await context.setOffline(false);
      phone = await context.newPage();
      await phone.goto(job);
      // The phone opens on the sign-in page and sends nothing until the
      // same person is back. It says nothing about the work there either:
      // nobody is signed in, and on a shared phone it may not be theirs.
      await expect(phone).toHaveURL(/\/login/);
      await expect(phone.locator('#held')).toBeHidden();
      await signIn(phone, tech);
      await phone.goto(job);
      // Signing in lands on the home page, which begins sending; leaving it
      // for the job at once can cut that short, and the job page is then
      // told "still being carried out" and asks again a few seconds later.
      await expect(phone.locator('#held')).toBeHidden({ timeout: 15_000 });

      // The board on the counter shows it, once, without anybody reloading.
      await expect(card).toContainText('1 sak upptäckt, inte prissatt');
      expect(await board.evaluate(() => (window as any).__notReloaded)).toBe(true);
    } finally {
      // The rest of the suite reads English. Each step is bounded and its
      // failure swallowed: this runs after a failure too, with the phone
      // wherever the failure left it -- on the sign-in page, say, where
      // there is no language control to wait for. Unbounded, the first
      // step waits out the whole test timeout and the report is "timeout
      // in cleanup" instead of the assertion that failed.
      const tidy = (step: () => Promise<unknown>) =>
        Promise.race([step(), new Promise(r => setTimeout(r, 8_000))]).catch(() => {});
      await tidy(() => readIn(board, ''));
      await tidy(() => deskCtx.close());
      await tidy(() => shopLanguage(browser, 'en'));
      await tidy(() => context.setOffline(false));
      await tidy(async () => {
        if (!/\/login/.test(phone.url())) await leave(phone);
        await signIn(phone, tech);
        await readIn(phone, '');
      });
    }
  });
});
