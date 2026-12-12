import { test, expect } from '@playwright/test';
import { nameCustomer, owner, pricedJob, signIn, signOut, tech } from './helpers';

// A check of who somebody is, kept apart from the customer record. It is
// recorded for one purpose with the law it rests on and a date it is kept
// until. The value typed is sealed and is not on the page afterwards: it is
// shown only when somebody asks, the last four characters or in full, and
// is gone again on the next page. A check may instead keep only a reference
// to where it was made. When the purpose ends the value is removed and the
// fact that the check was made stays. A technician is not let in at all.
//
// The value is made up and says so: it is no document's number.

test('an identity check is kept for one purpose, shown only when asked for, and removed when the purpose ends', async ({ page }) => {
  test.setTimeout(90_000);
  const n = String(Math.floor(Math.random() * 9000 + 1000));
  const name = 'Ida Identitet ' + n;
  // Four characters at the end that are nowhere else on the page.
  const last = 'Q' + n.slice(1).split('').reverse().join('');
  const value = 'TESTDOK-0000-' + last;

  await signIn(page, owner);
  // Checking a buyer under the money-laundering rules is car sales' business.
  await page.goto('/shop');
  const dealer = page.locator('form[action="/shop/modules"]:has(input[value=dealer])');
  if (await dealer.getByRole('button', { name: 'Switch on' }).count()) {
    await dealer.locator('input[name=reason]').fill('Vi säljer bilar');
    await dealer.getByRole('button', { name: 'Switch on' }).click();
  }

  // A customer, and from their card the page of checks: none yet.
  await pricedJob(page, 'IDK' + n.slice(1));
  await nameCustomer(page, name);
  await page.goto('/customers');
  await page.getByRole('link', { name }).first().click();
  await page.getByRole('link', { name: 'Identity checks' }).click();
  await expect(page).toHaveURL(/\/parties\/[0-9a-f-]{36}\/identity$/);
  const checks = page.url();
  await expect(page.getByRole('heading', { name: 'Identity checks: ' + name })).toBeVisible();
  await expect(page.getByText('No check has been recorded.')).toBeVisible();

  // Both a value and a reference is refused: one or the other.
  const record = page.locator(`form[action$="/identity"]`).last();
  await record.locator('select[name=purpose]').selectOption('aml_due_diligence');
  await record.locator('select[name=kind]').selectOption('id_document_check');
  await record.locator('input[name=value]').fill(value);
  await record.locator('input[name=reference]').fill('Pass, visat vid disken');
  await record.getByRole('button', { name: 'Record the check' }).click();
  await expect(page.getByRole('alert')).toContainText('give either the value or a reference to the check');
  await expect(page.locator('ul.lines li')).toHaveCount(0);

  // The value alone. The check is listed with its purpose, who made it, the
  // basis and the date it is kept until -- and the value is not on the page.
  await page.goto(checks);
  await record.locator('select[name=purpose]').selectOption('aml_due_diligence');
  await record.locator('select[name=kind]').selectOption('id_document_check');
  await record.locator('input[name=value]').fill(value);
  await record.getByRole('button', { name: 'Record the check' }).click();
  const row = page.locator('ul.lines > li').first();
  await expect(row).toContainText('ID document check');
  await expect(row).toContainText('Money-laundering due diligence');
  await expect(row).toContainText(`Verified by ${owner.name}, on the basis of a legal obligation.`);
  await expect(row).toContainText(/Kept until \d+ \w+ \d{4}\./);
  await expect(page.locator('body')).not.toContainText(value);
  await expect(page.locator('body')).not.toContainText(last);

  // Asked for, the last four; asked for in full, all of it.
  await row.getByRole('button', { name: 'Show the last four' }).click();
  await expect(row.locator('strong.mono')).toHaveText('•'.repeat(value.length - 4) + last);
  await expect(page.locator('body')).not.toContainText(value);
  await row.getByRole('button', { name: 'Show in full' }).click();
  await expect(row.locator('strong.mono')).toHaveText(value);

  // Opened again, the page has no value on it.
  await page.goto(checks);
  await expect(row).toContainText('ID document check');
  await expect(page.locator('body')).not.toContainText(last);

  // A check that keeps only where it was made has nothing to show.
  await record.locator('select[name=purpose]').selectOption('aml_due_diligence');
  await record.locator('select[name=kind]').selectOption('id_document_check');
  await record.locator('input[name=reference]').fill('Pass, visat vid disken ' + n);
  await record.getByRole('button', { name: 'Record the check' }).click();
  const referred = page.locator('ul.lines > li', { hasText: 'Pass, visat vid disken ' + n });
  await expect(referred).toContainText('Reference');
  await expect(referred.getByRole('button', { name: 'Show in full' })).toHaveCount(0);
  await signOut(page);

  // A technician mends cars and is not let onto the page.
  await signIn(page, tech);
  const refused = await page.goto(checks);
  expect(refused!.status()).toBeGreaterThanOrEqual(400);
  await expect(page.locator('body')).not.toContainText('ID document check');
  await signOut(page);

  // The purpose ends: the value is removed, and that the check was made stays.
  await signIn(page, owner);
  await page.goto(checks);
  const sealed = page.locator('ul.lines > li', { has: page.getByRole('button', { name: 'Show in full' }) });
  await expect(sealed).toHaveCount(1);
  await sealed.locator('input[name=reason]').fill('Affären blev inte av');
  await sealed.getByRole('button', { name: 'End the purpose and remove the value' }).click();
  await expect(page).toHaveURL(checks);
  const ended = page.locator('ul.lines > li', { hasText: 'The purpose ended on' });
  await expect(ended).toHaveCount(1);
  await expect(ended).toContainText('ID document check');
  await expect(page.getByRole('button', { name: 'Show in full' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Show the last four' })).toHaveCount(0);
});
