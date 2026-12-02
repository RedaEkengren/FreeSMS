import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// Who drove which car on the dealer plate: the owner records the licence and
// puts a plate under it, the plate is handed out on a car for a test drive,
// and it is out until it is handed back.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function local(daysAhead: number, hour: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(hour)}:00`;
}

test('a dealer plate is handed out on a car and handed back', async ({ page }) => {
  await signIn(page, owner);
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }
  // The car the plate goes on is one the system knows.
  const car = 'PRV' + String(Math.floor(Math.random() * 900 + 100));
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', car);
  await page.fill('[name=complaint]', 'Besiktning');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  await page.goto('/dealer/plates');
  await open(page);
  const licence = page.locator('form[action="/dealer/plates/licence"]');
  await licence.locator('input[name=reference]').fill('HL-2026-1');
  await licence.locator('input[name=from]').fill('2026-01-01');
  await licence.locator('input[name=to]').fill('2030-12-31');
  await licence.locator('input[name=insurer]').fill('Trygg AB');
  await licence.locator('input[name=policy]').fill('P-99');
  await licence.getByRole('button', { name: 'Record the licence' }).click();

  await open(page);
  const plate = 'HL' + String(Math.floor(Math.random() * 900 + 100));
  await page.locator('form[action="/dealer/plates/plate"] input[name=plate]').fill(plate);
  await page.getByRole('button', { name: 'Add the plate' }).click();
  await expect(page.locator('ul.lines li', { hasText: plate }).getByText('In the shop')).toBeVisible();

  const out = page.locator('form[action="/dealer/plates/out"]');
  await out.locator('select[name=plate]').selectOption({ label: plate });
  await out.locator('input[name=registration]').fill(car);
  await out.locator('select[name=purpose]').selectOption('test_drive');
  await out.locator('input[name=driver]').fill('Tess Provkörare');
  await out.locator('input[name=category]').fill('B');
  await out.locator('input[name=licence_ends]').fill('2032-06-30');
  await out.locator('input[name=back]').fill(local(1, 12));
  await out.getByRole('button', { name: 'Hand it out' }).click();
  await expect(page.locator('ul.lines li', { hasText: plate }).first().getByText('Out', { exact: true })).toBeVisible();

  await page.getByRole('button', { name: 'Back', exact: true }).first().click();
  await expect(page.locator('ul.lines li', { hasText: plate }).first().getByText('In the shop')).toBeVisible();
});
