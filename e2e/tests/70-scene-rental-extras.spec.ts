import { test, expect, Page } from '@playwright/test';
import { owner, signIn } from './helpers';

// An extra is priced once and chosen at the booking: it becomes a line of
// its own on the rental, per day or per rental. When the shop stops
// offering it, new bookings cannot choose it, and the one already made
// keeps its line. Runs after 59, which put the trailer S1 in the fleet at
// 800 kronor a day.

async function open(page: Page) {
  await page.evaluate(() => document.querySelectorAll('details').forEach((d) => (d.open = true)));
}

function stamp(daysAhead: number, hour: number): string {
  const d = new Date();
  d.setDate(d.getDate() + daysAhead);
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(hour)}:00`;
}

test('an extra is a line of its own on the rental, and stops being offered without touching it', async ({ page }) => {
  await signIn(page, owner);
  const extra = 'Spännband ' + String(Math.floor(Math.random() * 900 + 100));

  // The extra: 50 kronor a day.
  await page.goto('/rental/prices');
  await open(page);
  const add = page.locator('form[action="/rental/extras"]');
  await add.locator('input[name=name]').fill(extra);
  await add.locator('input[name=price]').fill('50');
  await add.locator('select[name=per]').selectOption('day');
  await add.getByRole('button', { name: 'Add the extra' }).click();

  // Booked for two days with the extra chosen.
  await page.goto('/rental');
  await page.locator('a[href^="/rental/units/"]', { hasText: 'S1' }).first().click();
  const unit = page.url();
  await open(page);
  const f = page.locator('form[action="/rental/bookings"]');
  await f.locator('input[name=from]').fill(stamp(50, 9));
  await f.locator('input[name=to]').fill(stamp(52, 9));
  await f.locator('input[name=renter_name]').fill('Tove Tillval');
  await f.locator('input[name=renter_phone]').fill('0701234568');
  await f.locator('label.check', { hasText: extra }).locator('input').check();
  await f.getByRole('button', { name: 'Book', exact: true }).click();
  await expect(page).toHaveURL(/\/rental\/bookings\/[0-9a-f-]{36}$/);
  const booking = page.url();

  // The rent and the extra are lines of their own: 1 600 and 100.
  const line = page.locator('ul.lines li', { hasText: extra });
  await expect(line).toContainText(/100\.00/);
  await expect(page.locator('dl dd').first()).toContainText(/1,700\.00/);

  // No longer offered: the next booking cannot choose it.
  await page.goto('/rental/prices');
  await page.locator('li', { hasText: extra }).getByRole('button', { name: 'Stop offering it' }).click();
  await page.goto(unit);
  await open(page);
  await expect(page.locator('form[action="/rental/bookings"] label.check', { hasText: extra })).toHaveCount(0);

  // The booking already made keeps its line and its total.
  await page.goto(booking);
  await expect(page.locator('ul.lines li', { hasText: extra })).toContainText(/100\.00/);
  await expect(page.locator('dl dd').first()).toContainText(/1,700\.00/);
});
