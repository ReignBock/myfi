import type { Page } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { signInNew, transactionRow } from './helpers';
import { ok, origin } from './seed';

// The date format and clock belong to one person, so the test signs in as
// someone new, with a bank connection of their own for the sync status,
// whose exact time shows on hover.

async function syncedLine(page: Page) {
	await page.goto('/accounts');
	return page.getByRole('main').locator('header .status time');
}

test('the date format and clock follow the person', async ({ page }, info) => {
	await signInNew(page, info, 'Date settings');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const token = await (await page.request.get(`${simplefinURL}/setup-token`)).text();
	const conn = await ok<{ id: number }>(
		await page.request.post('/api/v1/connections', { headers: origin, data: { setupToken: token } })
	);
	await ok(await page.request.post(`/api/v1/connections/${conn.id}/sync`, { headers: origin }));
	const account = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Cash box', kind: 'checking', startingBalanceCents: 5000, startingOn: today }
		})
	);
	await ok(
		await page.request.post(`/api/v1/accounts/${account.id}/entries`, {
			headers: origin,
			data: { postedOn: today, amountCents: -1250, description: 'Corner bakery' }
		})
	);

	// The defaults: Dec 17, 2026 and a 12-hour clock.
	await expect(await syncedLine(page)).toHaveAttribute(
		'title',
		/^[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{1,2}:\d{2} [AP]M$/
	);

	await page.goto('/profile');
	const settings = page.getByRole('region', { name: 'Dates and times' });
	const iso = settings.getByRole('radio', { name: '2026-12-17' });
	const clock = settings.getByRole('radio', { name: '24-hour (00:55)' });
	await expect(settings.getByRole('radio', { name: 'Dec 17, 2026' })).toBeChecked();
	await iso.check();
	await expect(iso).toBeEnabled();
	await clock.check();
	await expect(clock).toBeEnabled();
	await expect(iso).toBeChecked();
	await expect(clock).toBeChecked();

	const isoSynced = /^\d{4}-\d{2}-\d{2}, \d{2}:\d{2}$/;
	await expect(await syncedLine(page)).toHaveAttribute('title', isoSynced);
	await page.goto(`/accounts/${account.id}`);
	const bakery = transactionRow(
		page.getByRole('region', { name: 'Transactions' }),
		'Corner bakery'
	);
	const bakeryDate = bakery.getByRole('cell').first();
	await expect(bakeryDate).toHaveText(today);
	// The date's row is one line: who added it shows when it opens.
	await expect(bakery.getByText('Added manually', { exact: true })).toHaveCount(0);

	// The settings are saved on the server: a fresh page load keeps them.
	await page.reload();
	await expect(bakeryDate).toHaveText(today);
	await expect(await syncedLine(page)).toHaveAttribute('title', isoSynced);
	await page.goto('/profile');
	await expect(iso).toBeChecked();
	await expect(clock).toBeChecked();
});

test('arrow keys move through the choices and the last one is saved', async ({ page }, info) => {
	await signInNew(page, info, 'Date keys');
	const settings = page.getByRole('region', { name: 'Dates and times' });
	// Each save takes a while, so later picks arrive while one is running.
	await page.route('**/api/v1/profile/date-settings', async (route) => {
		await new Promise((r) => setTimeout(r, 300));
		await route.continue();
	});

	const first = settings.getByRole('radio', { name: 'Dec 17, 2026' });
	await first.focus();
	for (let i = 0; i < 3; i++) await page.keyboard.press('ArrowDown');
	const last = settings.getByRole('radio', { name: '17/12/2026' });
	await expect(last).toBeFocused();
	await expect(last).toBeChecked();

	const clock = settings.getByRole('radio', { name: '12-hour (12:55 AM)' });
	await clock.focus();
	await page.keyboard.press('ArrowDown');
	const h24 = settings.getByRole('radio', { name: '24-hour (00:55)' });
	await expect(h24).toBeFocused();
	await expect(h24).toBeChecked();

	// The last pick of each group is what the server keeps.
	await expect
		.poll(async () => {
			const me = await (await page.request.get('/api/v1/me')).json();
			return `${me.dates.dateFormat} ${me.dates.clock}`;
		})
		.toBe('dmy-slash 24h');
	await page.unroute('**/api/v1/profile/date-settings');
	await page.reload();
	await expect(last).toBeChecked();
	await expect(h24).toBeChecked();
});

test('a failed save puts the saved choice back', async ({ page }, info) => {
	await signInNew(page, info, 'Date fails');
	const settings = page.getByRole('region', { name: 'Dates and times' });
	await page.route('**/api/v1/profile/date-settings', (route) =>
		route.fulfill({
			status: 500,
			contentType: 'application/problem+json',
			body: JSON.stringify({ type: 'about:blank', title: 'Internal Server Error', status: 500 })
		})
	);
	await settings.getByRole('radio', { name: '2026-12-17' }).click();
	await expect(settings.getByRole('alert')).toHaveText(
		'The date settings could not be saved. Try again.'
	);
	await expect(settings.getByRole('radio', { name: 'Dec 17, 2026' })).toBeChecked();
	await expect(settings.getByRole('radio', { name: '2026-12-17' })).not.toBeChecked();
});
