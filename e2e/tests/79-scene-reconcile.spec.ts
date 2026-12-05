import { test, expect } from '@playwright/test';
import { tech, desk, owner, signIn, signOut, getApproved } from './helpers';

// The bank's statement against what was recorded as paid. An invoice is paid
// partly in cash and the rest through the bank; the bank payment stands as
// unmatched until a statement line of the same amount is matched to it, the
// cash never appears, a line of some other amount finds no payment, a match
// can be undone, and a statement imported twice is recorded once.

const sek = (minor: number) => 'SEK ' + (minor / 100).toLocaleString('en-US', { minimumFractionDigits: 2 });

test('the bank statement is matched to the payments recorded through the bank', async ({ page }) => {
  test.setTimeout(120_000);
  const n = Math.floor(Math.random() * 900 + 100);
  const price = 1000 + n;
  const bankMinor = price * 125 - 10000; // 25 % VAT, less 100 kronor in cash
  const ref = 'OCR' + n;

  await signIn(page, desk);
  await page.goto('/jobs/new');
  await page.fill('input[name=registration]', 'BNK' + n);
  await page.fill('[name=complaint]', 'Service');
  await page.getByRole('button', { name: 'Open the job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[0-9a-f-]{36}$/);
  const job = page.url();
  await page.getByRole('link', { name: 'Say who is paying' }).click();
  await page.fill('form[action$="/customer"] input[name=name]', 'Berit Bankgiro');
  await page.getByRole('button', { name: 'Save and use' }).click();
  await page.fill('input[form=add-line][name=description]', 'Service');
  await page.fill('input[form=add-line][name=unit_price]', String(price));
  await page.locator('button[form=add-line]').click();
  await expect(page.locator('table.lines-table tbody tr', { hasText: 'Service' })).toBeVisible();
  await getApproved(page);
  await signOut(page);
  await signIn(page, tech);
  await page.goto(job);
  await page.getByRole('button', { name: 'Start work' }).click();
  await page.getByRole('button', { name: 'It is ready' }).click();
  await signOut(page);

  // A hundred kronor in cash at the counter, the rest by bank with a reference.
  await signIn(page, desk);
  await page.goto(job);
  await page.getByRole('button', { name: 'Invoice it' }).click();
  await page.getByRole('link', { name: /A-\d+/ }).first().click();
  const pay = page.locator('form[action$="/payments"]');
  const today = await pay.locator('input[name=paid_on]').inputValue();
  await pay.locator('input[name=amount]').fill('100');
  await pay.locator('select[name=method]').selectOption('cash');
  await pay.getByRole('button', { name: 'Record the payment' }).click();
  await pay.locator('select[name=method]').selectOption('bank');
  await pay.locator('input[name=reference]').fill(ref);
  await pay.getByRole('button', { name: 'Record the payment' }).click();
  await signOut(page);

  // The owner opens the reconciliation: the bank payment has no line yet,
  // and the cash is not there at all.
  await signIn(page, owner);
  await page.goto('/shop');
  await page.getByRole('link', { name: 'Reconciliation' }).click();
  const open = page.locator('h2:has-text("Payments with no line") + ul.lines');
  const waiting = open.locator('li', { hasText: ref });
  await expect(waiting).toContainText(sek(bankMinor));
  await expect(waiting).toContainText('bank');
  await expect(page.locator('main')).not.toContainText(/·\s*cash/);

  // The statement's line of the same amount offers that payment; matched.
  const add = page.locator('form[action="/reconcile/lines"]');
  await add.locator('input[name=booked_on]').fill(today);
  await add.locator('input[name=amount]').fill((bankMinor / 100).toFixed(2));
  await add.locator('input[name=reference]').fill('Bankgiro ' + n);
  await add.getByRole('button', { name: 'Add the line' }).click();
  const line = page.locator('h2:has-text("Lines with no payment") + ul.lines li', { hasText: 'Bankgiro ' + n });
  await expect(line).toContainText(sek(bankMinor));
  await expect(line.locator('select[name=payment] option', { hasText: ref })).toHaveCount(1);
  await line.locator('select[name=payment]').selectOption({ label: await line.locator('select[name=payment] option', { hasText: ref }).innerText() });
  await line.getByRole('button', { name: 'Match', exact: true }).click();
  const matched = page.locator('h2:has-text("Matched") + ul.lines li', { hasText: 'Bankgiro ' + n });
  await expect(matched).toContainText(sek(bankMinor));
  await expect(waiting).toHaveCount(0);
  await expect(line).toHaveCount(0);

  // A line of an amount nobody recorded finds no payment, and says so.
  await add.locator('input[name=booked_on]').fill(today);
  await add.locator('input[name=amount]').fill('7.' + String(n).slice(0, 2));
  await add.locator('input[name=reference]').fill('Okänd ' + n);
  await add.getByRole('button', { name: 'Add the line' }).click();
  await expect(page.locator('ul.lines li', { hasText: 'Okänd ' + n })).toContainText('No unmatched payment of this amount.');

  // A match made by mistake is undone, and both are open again.
  await matched.getByRole('button', { name: 'Undo the match' }).click();
  await expect(waiting).toBeVisible();
  await expect(line).toBeVisible();

  // The bank's file, imported twice: a line with the bank's own id is there once.
  const csv = `${today};${(-(n + 0.5)).toFixed(2)};Bankavgift ${n};BANK-${n}-1\n`;
  for (let i = 0; i < 2; i++) {
    await page.locator('form[action="/reconcile/import"] input[name=file]').setInputFiles({ name: 'utdrag.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });
    await page.getByRole('button', { name: 'Import', exact: true }).click();
    await expect(page.locator('ul.lines li', { hasText: 'Bankavgift ' + n }).first()).toBeVisible();
  }
  await expect(page.locator('ul.lines li', { hasText: 'Bankavgift ' + n })).toHaveCount(1);
});
