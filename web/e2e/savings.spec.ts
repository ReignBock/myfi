import type { APIRequestContext } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { longDay, openRow, rowAction, signInNew, transactionRow } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as a family member of its own, named for the test and
// the project, so its accounts never meet another project's. page.route
// does not see requests the service worker answers, so the worker is kept
// out. The rate warning needs synced daily balances, which the fake Bridge
// does not give; Vitest and the Go tests cover it.
test.use({ serviceWorkers: 'block' });

/** The first of the month n months from the month of d. */
function firstOf(d: string, n: number): string {
	const [y, m] = d.split('-').map(Number) as [number, number];
	return new Date(Date.UTC(y, m - 1 + n, 1)).toISOString().slice(0, 10);
}

async function done(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<void> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
}

async function addSavings(page: import('@playwright/test').Page, today: string): Promise<number> {
	const a = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'High-Yield Savings',
				kind: 'savings',
				startingBalanceCents: 1845012,
				startingOn: firstOf(today, -2)
			}
		})
	);
	return a.id;
}

test('a savings account keeps its rate and interest', async ({ page }, info) => {
	await signInNew(page, info, 'Savings page');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const id = await addSavings(page, today);

	// Two interest payments added manually: last month and today.
	const paid = [
		{ on: firstOf(today, -1), cents: 6210, text: '$62.10' },
		{ on: today, cents: 3105, text: '$31.05' }
	];
	for (const p of paid) {
		await done(
			await page.request.post(`/api/v1/accounts/${id}/entries`, {
				headers: origin,
				data: { postedOn: p.on, amountCents: p.cents, description: 'Interest paid' }
			})
		);
	}

	await page.goto(`/accounts/${id}`);
	// No tabs on a savings account: its transactions under their heading.
	await expect(page.getByRole('navigation', { name: 'Account views' })).toHaveCount(0);
	await expect(page.getByRole('heading', { name: 'Transactions', level: 2 })).toBeVisible();
	await expect(page.getByText('The rate is checked only on a synced account.')).toHaveCount(0);
	const figures = page.getByRole('list', { name: 'Key figures' });
	const rate = figures.getByRole('listitem').filter({ hasText: 'Rate' });
	await expect(rate.getByText('None', { exact: true })).toBeVisible();

	// Change opens the rate form in a popup; saving shows a loading state.
	let release = () => {};
	const held = new Promise<void>((r) => (release = r));
	await page.route('**/api/v1/accounts/*/savings-rates/*', async (route) => {
		await held;
		await route.continue();
	});
	await rate.getByRole('button', { name: 'Change' }).click();
	const form = page.getByRole('dialog', { name: 'Rate' });
	await form.getByLabel('Rate (APY)').fill('4.10');
	await form.getByLabel('From').fill(firstOf(today, -1));
	await form.getByRole('button', { name: 'Save rate' }).click();
	await expect(form.getByRole('button', { name: 'Saving' })).toBeDisabled();
	release();
	await expect(form).toBeHidden();
	await expect(rate.getByText('4.10% APY', { exact: true })).toBeVisible();
	await expect(rate.getByText(`Since ${longDay(firstOf(today, -1))}`)).toBeVisible();
	await page.unroute('**/api/v1/accounts/*/savings-rates/*');

	// Each hand entry is marked as interest from the transaction list.
	const transactions = page.getByRole('region', { name: 'Transactions' });
	await expect(transactions.getByText('Interest', { exact: true })).toHaveCount(0);
	for (const p of paid) {
		const name = `Interest paid, ${longDay(p.on)}`;
		await rowAction(transactions, name, 'Mark as interest');
		await expect(
			transactionRow(transactions, name).getByText('Interest', { exact: true })
		).toBeVisible();
	}
	await expect(transactions.getByText('Interest', { exact: true })).toHaveCount(2);
	for (const p of paid) {
		const menu = await openRow(transactions, `Interest paid, ${longDay(p.on)}`);
		await expect(menu.getByRole('button', { name: 'Not interest', exact: true })).toBeVisible();
		await expect(menu.getByRole('button', { name: 'Mark as interest', exact: true })).toHaveCount(
			0
		);
	}

	// The year's interest is a figure; By month opens the chart, with a bar
	// for each month of this year with interest, and its table.
	const year = today.slice(0, 4);
	const shown = paid.filter((p) => p.on.startsWith(year));
	const total = shown.reduce((s, p) => s + p.cents, 0);
	const totalText = `$${Math.floor(total / 100)}.${String(total % 100).padStart(2, '0')}`;
	const interest = figures.getByRole('listitem').filter({ hasText: `Interest in ${year}` });
	await expect(interest.getByText(totalText, { exact: true })).toBeVisible();
	await interest.getByRole('button', { name: 'By month' }).click();
	const earned = page.getByRole('dialog', { name: 'Interest by month' });
	await expect(earned.getByText(`${year} so far:`)).toBeVisible();
	await expect(earned.locator('rect.bar')).toHaveCount(shown.length);
	await earned.getByRole('button', { name: 'Show as table' }).click();
	const table = earned.getByRole('table');
	for (const p of shown) {
		await expect(table.getByRole('cell', { name: p.text, exact: true })).toBeVisible();
	}
	await page.keyboard.press('Escape');
	await expect(earned).toBeHidden();

	// A second rate from today; the history lists the newest first.
	await rate.getByRole('button', { name: 'Change' }).click();
	await form.getByLabel('Rate (APY)').fill('3.85');
	await form.getByLabel('From').fill(today);
	await form.getByRole('button', { name: 'Save rate' }).click();
	await expect(form).toBeHidden();
	await expect(rate.getByText('3.85% APY', { exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Rate History', exact: true }).click();
	const history = page.getByRole('region', { name: 'Rate History' });
	const rows = history.getByRole('row').filter({ has: page.getByRole('rowheader') });
	await expect(rows).toHaveCount(2);
	await expect(rows.nth(0)).toContainText('3.85%');
	await expect(rows.nth(0).getByRole('rowheader')).toHaveText(longDay(today));
	await expect(rows.nth(1)).toContainText('4.10%');

	// Editing a row onto another row's date is refused, and both stay.
	await history.getByRole('button', { name: `Edit the rate from ${longDay(today)}` }).click();
	await history.getByLabel('From').fill(firstOf(today, -1));
	await history.getByRole('button', { name: 'Save rate' }).click();
	await expect(
		history.getByText(
			`There is already a rate from ${longDay(firstOf(today, -1))}. Edit that one instead.`
		)
	).toBeVisible();
	await history.getByRole('button', { name: 'Cancel' }).click();
	await expect(rows).toHaveCount(2);
	await expect(rows.nth(1)).toContainText('4.10%');

	// Remove takes a row out, and the earlier rate is current again.
	await history.getByRole('button', { name: `Remove the rate from ${longDay(today)}` }).click();
	await expect(rows).toHaveCount(1);
	await expect(rows.first()).toContainText('4.10%');
	await page.keyboard.press('Escape');
	await expect(rate.getByText('4.10% APY', { exact: true })).toBeVisible();
});

test('the loan comparison starts with the savings rate', async ({ page }, info) => {
	await signInNew(page, info, 'Savings loan');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const savings = await addSavings(page, today);
	await done(
		await page.request.put(`/api/v1/accounts/${savings}/savings-rates/${firstOf(today, -1)}`, {
			headers: origin,
			data: { rateBp: 410 }
		})
	);

	// A manual loan with details.
	const loan = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Car loan', kind: 'loan', startingBalanceCents: -100000, startingOn: today }
		})
	);
	await done(
		await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
			headers: origin,
			data: { dueDay: 1, rateBp: 1200, paymentCents: 15000, termMonths: 12 }
		})
	);

	await page.goto(`/accounts/${loan.id}?tab=compare`);
	const faster = page.getByRole('region', { name: 'Pay faster or save', exact: true });
	await expect(faster.getByLabel('Savings rate (APY)')).toHaveValue('4.10');
	// The account fills in its rate; a typed rate reads as Custom rate.
	const account = faster.getByRole('combobox', { name: 'Savings account' });
	await expect(account.locator('option:checked')).toHaveText(/, 4\.10%$/);
	await faster.getByLabel('Savings rate (APY)').fill('5');
	await expect(account.locator('option:checked')).toHaveText('Custom rate');
	await account.selectOption({ index: 0 });
	await expect(faster.getByLabel('Savings rate (APY)')).toHaveValue('4.10');
	await faster.getByLabel('Extra each month').fill('100');
	await expect(faster.getByRole('region', { name: 'Pay faster', exact: true })).toBeVisible();
	await expect(faster.getByRole('region', { name: 'Save instead', exact: true })).toBeVisible();
});

test('the first deposit marked as interest offers to track ones like it', async ({
	page
}, info) => {
	await signInNew(page, info, 'Interest tracking');
	const token = await (await page.request.get(`${simplefinURL}/setup-token`)).text();
	const conn = await ok<{ id: number }>(
		await page.request.post('/api/v1/connections', { headers: origin, data: { setupToken: token } })
	);
	await ok(await page.request.post(`/api/v1/connections/${conn.id}/sync`, { headers: origin }));
	const accounts = await ok<{ id: number; name: string }[]>(
		await page.request.get('/api/v1/accounts?view=mine')
	);
	const savings = accounts.find((a) => a.name === 'Rainy Day Savings')!;

	await page.goto(`/accounts/${savings.id}`);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	await expect(transactionRow(transactions, 'INTEREST PAID')).toHaveCount(1);
	await rowAction(transactions, 'INTEREST PAID', 'Mark as interest');
	const ask = page.getByRole('dialog', { name: 'Track similar transactions as interest?' });
	await expect(
		ask.getByText('myFi will count deposits described like "INTEREST PAID" as interest.')
	).toBeVisible();
	await ask.getByRole('button', { name: 'Track them' }).click();
	await expect(ask).toBeHidden();

	// Settings says what is tracked, and Stop tracking interest ends it.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const settings = page.getByRole('dialog', { name: 'Account Settings' });
	await expect(
		settings.getByText(/^myFi counts transactions like this one as interest: "INTEREST PAID"/)
	).toBeVisible();
	// What counts as interest decides what counts for the deposit, so Savings cover loads again.
	const coverage = page.waitForResponse('**/api/v1/savings-coverage');
	await settings.getByRole('button', { name: 'Stop tracking interest' }).click();
	await coverage;
	await expect(settings.getByRole('button', { name: 'Stop tracking interest' })).toHaveCount(0);
});
