import type { APIRequestContext, BrowserContext, Page } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { openControlled, signInNew } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as people of its own, named for the test and the
// project, so a connection, finance days and Sync now limits never meet
// another project's. The fake Bridge serves web/e2e/simplefin-seed.json:
// checking 4102.55 and 1317.63, savings 1000.00, a card owing 1284.10. A
// connection made with an errors token also gets a con.auth error for a
// second bank; every other connection syncs clean.

const opened: BrowserContext[] = [];
test.afterEach(async () => {
	await Promise.all(opened.splice(0).map((c) => c.close()));
});

type Account = { id: number; name: string; shownName: string };

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** "2026-12-18" as the page shows it: "Dec 18". */
function short(m: number, d: number): string {
	return `${months[m - 1]} ${d}`;
}

async function me(request: APIRequestContext): Promise<{ person: { id: number }; today: string }> {
	return ok(await request.get('/api/v1/me'));
}

/**
 * Connects the signed-in person to the fake Bridge and returns the
 * connection's ID. With errors, the connection gets the seed's scoped errors.
 */
async function connect(page: Page, errors = false): Promise<number> {
	const path = errors ? '/setup-token?errors=1' : '/setup-token';
	const token = await (await page.request.get(`${simplefinURL}${path}`)).text();
	const conn = await ok<{ id: number }>(
		await page.request.post('/api/v1/connections', {
			headers: origin,
			data: { setupToken: token }
		})
	);
	return conn.id;
}

test('overview totals', async ({ page, browser }, info) => {
	// The person whose overview this is: synced accounts, one finance day.
	await signInNew(page, info, 'Overview');
	const self = await me(page.request);
	const conn = await connect(page, true);
	await ok(await page.request.post(`/api/v1/connections/${conn}/sync`, { headers: origin }));
	const mine = await ok<Account[]>(await page.request.get('/api/v1/accounts?view=mine'));
	const card = mine.find((a) => a.name === 'Rewards Card')!;

	// The finance day is today, the only day with a synced balance. The card
	// is due on the 18th, which then belongs to today's finance day. On the
	// 18th itself a payment due that day belongs to the finance day before,
	// so the card is due on the 19th instead.
	const [y, m, d] = self.today.split('-').map(Number) as [number, number, number];
	const dueDay = d === 18 ? 19 : 18;
	const dueM = d < dueDay ? m : (m % 12) + 1;
	await ok(
		await page.request.put('/api/v1/me/finance-days', { headers: origin, data: { days: [d] } })
	);
	const details = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay, rateBp: 2499, minPaymentCents: 3500 }
	});
	expect(details.ok(), await details.text()).toBe(true);

	// Someone else shares a manual loan, predicted since its start.
	const otherContext = await browser.newContext();
	opened.push(otherContext);
	const other = await otherContext.newPage();
	await signInNew(other, info, 'Overview sharer');
	const start = new Date(Date.UTC(y, m - 1, d - 60)).toISOString().slice(0, 10);
	const loan = await ok<Account>(
		await other.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Family car loan',
				kind: 'loan',
				startingBalanceCents: -500000,
				startingOn: start
			}
		})
	);
	const loanDetails = await other.request.put(`/api/v1/accounts/${loan.id}/details`, {
		headers: origin,
		data: { dueDay: 1, rateBp: 600, paymentCents: 20000, termMonths: 36 }
	});
	expect(loanDetails.ok(), await loanDetails.text()).toBe(true);
	const share = await other.request.put(`/api/v1/accounts/${loan.id}/shares/${self.person.id}`, {
		headers: origin,
		data: { rights: 'view' }
	});
	expect(share.ok(), await share.text()).toBe(true);

	// With an account, the landing page opens Overview.
	await page.goto('/');
	await page.waitForURL((u) => u.pathname === '/overview');
	await expect(page.getByRole('heading', { name: 'Overview', level: 1 })).toBeVisible();
	const views = page.getByRole('navigation', { name: 'View' });
	await expect(views.getByRole('link', { name: 'Ours' })).toHaveAttribute('aria-current', 'page');

	// Ours lists the shared loan, its balance marked predicted.
	const accounts = page.getByRole('region', { name: 'Accounts' });
	const loanRow = accounts.getByRole('listitem').filter({ hasText: 'Family car loan' });
	await expect(loanRow).toBeVisible();
	await expect(loanRow.getByText('Predicted', { exact: true })).toBeVisible();
	await expect(page.getByRole('region', { name: 'Cash right now' })).toContainText('$6,420.18');

	// Mine leaves it out.
	await views.getByRole('link', { name: 'Mine' }).click();
	await page.waitForURL((u) => u.searchParams.get('view') === 'mine');
	await expect(views.getByRole('link', { name: 'Mine' })).toHaveAttribute('aria-current', 'page');
	await expect(accounts.getByText('Rewards Card')).toBeVisible();
	await expect(accounts.getByText('Family car loan')).toHaveCount(0);

	// Cash is 4102.55 + 1317.63 + 1000.00, each account with its last sync.
	const cash = page.getByRole('region', { name: 'Cash right now' });
	await expect(cash.getByText('$6,420.18', { exact: true })).toBeVisible();
	for (const [name, amount] of [
		['Everyday Checking', '$4,102.55'],
		['Bills Checking', '$1,317.63'],
		['Rainy Day Savings', '$1,000']
	]) {
		const row = cash.getByRole('listitem').filter({ hasText: name! });
		await expect(row.getByText(amount!, { exact: true })).toBeVisible();
		await expect(row.getByText(/^Synced .+, \d{1,2}:\d{2}\s[AP]M$/)).toBeVisible();
	}
	await expect(cash.getByText('Rewards Card')).toHaveCount(0);

	// The card belongs to today's finance day, with its real due date.
	const dueList = page
		.getByRole('region', { name: 'Due by finance day' })
		.getByRole('list', { name: `Finance day ${short(m, d)}` });
	const cardRow = dueList.getByRole('listitem').filter({ hasText: 'Rewards Card' });
	await expect(cardRow).toBeVisible();
	await expect(cardRow.getByText(`Due ${short(dueM, dueDay)}`)).toBeVisible();
	await expect(cardRow.getByText('$1,284.10', { exact: true })).toBeVisible();
	await expect(cardRow.getByText('Not paid yet')).toBeVisible();

	// Left after is cash minus the uncovered card: 642018 - 128410.
	await expect(page.getByRole('region', { name: 'Left after those' })).toContainText('$5,136.08');

	// The other bank's sign-in error needs attention.
	await expect(
		page
			.getByRole('region', { name: 'Needs attention' })
			.getByText('Sign in again at Example Credit Union.')
	).toBeVisible();

	// Back to Ours, the loan is listed again.
	await views.getByRole('link', { name: 'Ours' }).click();
	await expect(loanRow).toBeVisible();
});

test('overview offline', async ({ page, context }, info) => {
	await signInNew(page, info, 'Overview offline');
	await connect(page);
	const { today } = await me(page.request);
	await ok(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Cash box', kind: 'savings', startingBalanceCents: 25000, startingOn: today }
		})
	);

	await openControlled(page, '/overview');
	// The total and the one account it is made of.
	const cash = page.getByRole('region', { name: 'Cash right now' });
	await expect(cash.getByText('$250', { exact: true })).toHaveCount(2);
	const syncNow = page.getByRole('button', { name: 'Sync now' });
	await expect(syncNow).toBeEnabled();

	await context.setOffline(true);
	await page.reload();
	await expect(cash.getByText('$250', { exact: true })).toHaveCount(2);
	await expect(page.getByRole('status').filter({ hasText: "You're offline" })).toHaveText(
		/^You're offline\. Showing what was saved at \d{1,2}:\d{2} (AM|PM)\. It may be out of date\.$/
	);
	await expect(syncNow).toBeDisabled();
	await expect(syncNow).toHaveAccessibleDescription('Needs a connection');

	await context.setOffline(false);
	await expect(syncNow).toBeEnabled();
});
