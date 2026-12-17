import type { Page } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { ok, origin } from './seed';

// The date format and clock belong to one person, so the test signs in as
// someone new, with a bank connection of their own for the sync line.

async function overviewSynced(page: Page) {
	await page.goto('/overview');
	const cash = page.getByRole('region', { name: 'Cash right now' });
	return cash
		.getByRole('listitem')
		.filter({ hasText: 'Everyday Checking' })
		.getByText(/^Synced /);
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
	await expect(await overviewSynced(page)).toHaveText(
		/^Synced [A-Z][a-z]{2} \d{1,2}, \d{4}, \d{1,2}:\d{2} [AP]M$/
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

	const isoSynced = /^Synced \d{4}-\d{2}-\d{2}, \d{2}:\d{2}$/;
	await expect(await overviewSynced(page)).toHaveText(isoSynced);
	await page.goto(`/accounts/${account.id}`);
	await expect(page.getByText(`${today}, entered by hand`, { exact: true })).toBeVisible();

	// The settings are saved on the server: a fresh page load keeps them.
	await page.reload();
	await expect(page.getByText(`${today}, entered by hand`, { exact: true })).toBeVisible();
	await expect(await overviewSynced(page)).toHaveText(isoSynced);
	await page.goto('/profile');
	await expect(iso).toBeChecked();
	await expect(clock).toBeChecked();
});
