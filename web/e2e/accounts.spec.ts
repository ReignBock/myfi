import type { APIRequestContext, BrowserContext, Page } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { changeLine } from './history';
import {
	longDay,
	openControlled,
	openRow,
	rowAction,
	rowBelow,
	signInNew,
	transactionRow
} from './helpers';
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

/** 2026, 12, 18 as the page shows it by default: "Dec 18, 2026". */
function short(y: number, m: number, d: number): string {
	return `${months[m - 1]} ${d}, ${y}`;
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
	const dueY = d < dueDay || m < 12 ? y : y + 1;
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
	await expect(views.getByRole('link', { name: 'Shared' })).toHaveAttribute('aria-current', 'page');

	// Shared lists the shared loan under Long Term Debt, its balance marked
	// predicted, and so the long term total too. The card is critical debt.
	const cash = page.getByRole('region', { name: 'Current balance' });
	const critical = page.getByRole('region', { name: 'Critical Debt' });
	const longTerm = page.getByRole('region', { name: 'Long Term Debt' });
	const loanRow = longTerm.getByRole('row').filter({ hasText: 'Family car loan' });
	await expect(loanRow).toBeVisible();
	await expect(loanRow.getByText('Estimate', { exact: true })).toBeVisible();
	await expect(longTerm.locator('thead').getByText('Estimate')).toBeVisible();
	await expect(critical.getByText('Family car loan')).toHaveCount(0);
	await expect(
		critical.getByRole('row').filter({ hasText: 'Rewards Card' }).getByText('Credit card')
	).toBeVisible();
	await expect(cash.getByText('$6,420.18', { exact: true })).toBeVisible();

	// On Accounts the shared loan's tags say who shared it; its amount is
	// negative, with no Owes, and an Estimate tag before it.
	await page.goto('/accounts');
	const accountsLoan = page
		.getByRole('region', { name: 'Loans' })
		.getByRole('row')
		.filter({ hasText: 'Family car loan' });
	await expect(accountsLoan.getByRole('list', { name: 'Tags' }).getByRole('listitem')).toHaveText(
		['Loan', 'Manual', /^Shared by Overview sharer/],
		{ useInnerText: true }
	);
	await expect(accountsLoan.locator('td.amt')).toHaveText(/^Estimate\s*-\$/, {
		useInnerText: true
	});
	await page.goto('/overview');

	// Personal leaves it out: no long term debt, and the critical debt is the
	// card alone, not predicted.
	await views.getByRole('link', { name: 'Personal' }).click();
	await page.waitForURL((u) => u.searchParams.get('view') === 'mine');
	await expect(views.getByRole('link', { name: 'Personal' })).toHaveAttribute(
		'aria-current',
		'page'
	);
	await expect(longTerm).toHaveCount(0);
	await expect(critical.locator('thead th.amt')).toHaveText('-$1,284.10');
	await expect(critical.locator('thead').getByText('Estimate')).toHaveCount(0);
	const mineCard = critical.getByRole('row').filter({ hasText: 'Rewards Card' });
	await expect(mineCard.getByText('-$1,284.10', { exact: true })).toBeVisible();

	// The current balance is the cash: 4102.55 + 1317.63 + 1000.00.
	await expect(cash.getByText('$6,420.18', { exact: true })).toBeVisible();
	for (const [name, amount] of [
		['Everyday Checking', '$4,102.55'],
		['Bills Checking', '$1,317.63'],
		['Rainy Day Savings', '$1,000']
	]) {
		const row = cash.getByRole('row').filter({ hasText: name! });
		await expect(row.getByText(amount!, { exact: true })).toBeVisible();
	}
	await expect(cash.getByText('Rewards Card')).toHaveCount(0);

	// The card belongs to today's finance day, with its real due date.
	const dueList = page
		.getByRole('region', { name: 'Allocated on finance day' })
		.getByRole('rowgroup', { name: `Finance day ${short(y, m, d)}` });
	const cardRow = dueList.getByRole('row').filter({ hasText: 'Rewards Card' });
	await expect(cardRow).toBeVisible();
	await expect(cardRow.getByText(`Due ${short(dueY, dueM, dueDay)}`)).toBeVisible();
	await expect(cardRow.getByText('$1,284.10', { exact: true })).toBeVisible();
	const status = cardRow.getByRole('button', { name: 'Not paid yet', exact: true });
	await status.focus();
	await page.keyboard.press('Enter');
	await expect(cardRow.getByText(/^No payment counts toward this amount/)).toBeVisible();
	await page.keyboard.press('Escape');

	// Left after is cash minus the uncovered card: 642018 - 128410.
	// Balance after allocation closes the due table.
	await expect(
		page
			.getByRole('region', { name: 'Allocated on finance day' })
			.locator('tfoot')
			.getByText('$5,136.08', { exact: true })
	).toBeVisible();

	// The figures at the top: the balance, what is allocated, what is left, and the debts.
	const figures = page.getByRole('list', { name: 'Key figures' });
	await expect(figures.locator('dfn')).toHaveText(
		[
			'Current balance',
			/^Allocated on finance day\s*\?$/,
			/^Balance after allocation\s*\?$/,
			/^Critical Debt\s*\?$/,
			/^Long Term Debt\s*\?$/
		],
		{ useInnerText: true }
	);
	await expect(
		figures
			.getByRole('listitem')
			.filter({ hasText: 'Balance after allocation' })
			.getByText('$5,136.08')
	).toBeVisible();

	// The other bank's sign-in error is an alert.
	await expect(
		page.getByRole('region', { name: 'Alerts' }).getByText('Sign in again at Example Credit Union.')
	).toBeVisible();

	// Back to Shared, the loan is listed again.
	await views.getByRole('link', { name: 'Shared' }).click();
	await expect(loanRow).toBeVisible();
});

test('Overview fits a narrow phone', async ({ page }, info) => {
	await signInNew(page, info, 'Overview narrow');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const loan = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Mortgage of the summerhouse',
				kind: 'loan',
				startingBalanceCents: -42500000,
				startingOn: today
			}
		})
	);
	const details = await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
		headers: origin,
		data: { dueDay: Number(today.slice(8)), rateBp: 650, paymentCents: 1234567, termMonths: 60 }
	});
	expect(details.ok(), await details.text()).toBe(true);
	// The widest row there is: an estimate that nobody has paid yet.
	await page.context().route(/\/api\/v1\/overview\b/, async (route) => {
		const response = await route.fetch();
		const json = (await response.json()) as { due: object[] };
		for (const d of json.due) Object.assign(d, { predicted: true });
		await route.fulfill({ response, json });
	});
	await page.setViewportSize({ width: 320, height: 800 });
	await page.goto('/overview');
	const due = page.locator('#due');
	await expect(
		due.getByRole('row').filter({ hasText: 'Mortgage of the summerhouse' })
	).toBeVisible();
	await expect(due.getByText('Not paid yet').first()).toBeVisible();
	await expect(due.getByText('Estimate').first()).toBeVisible();
	for (const table of await page.getByRole('table').all()) {
		const box = (await table.boundingBox())!;
		expect(box.x + box.width).toBeLessThanOrEqual(320 - 16);
	}

	// The "?" of a figure stays on the line of its label's last word.
	for (const width of [320, 390]) {
		await page.setViewportSize({ width, height: 800 });
		const offsets = await page.locator('.figure .label').evaluateAll((labels) =>
			labels.flatMap((l) => {
				const mark = l.querySelector('.help-tip button')?.getBoundingClientRect();
				const line = [...(l.querySelector('a, .words')?.getClientRects() ?? [])].at(-1);
				if (!mark || !line) return [];
				return [Math.abs((mark.top + mark.bottom) / 2 - (line.top + line.bottom) / 2)];
			})
		);
		expect(offsets.length).toBeGreaterThan(0);
		expect(Math.max(...offsets)).toBeLessThan(8);
	}
});

test("an account's transactions fit every phone", async ({ page }, info) => {
	await signInNew(page, info, 'Account narrow');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const add = async (path: string, data: object) =>
		ok<{ id: number }>(await page.request.post(path, { headers: origin, data }));
	// Each row is on an account of its own, and all are on one: a wide row can
	// make room for another.
	const bill = { name: 'Homeowners insurance', expectedCents: 1234567, repeat: 'yearly' };
	const names = ['PAYPAL*STREAMCO', 'WWW.EXAMPLESHOP.COM'];
	const paths: string[] = [];
	const accounts: number[] = [];
	for (const [i, rows] of [[], [names[0]!], [names[1]!], names].entries()) {
		const account = await add('/api/v1/accounts', {
			name: `Pantry cash ${i}`,
			kind: 'checking',
			startingBalanceCents: 1,
			startingOn: today
		});
		if (i !== 2)
			await add('/api/v1/bills', { ...bill, firstOn: today, paidFromAccountId: account.id });
		for (const description of rows)
			await add(`/api/v1/accounts/${account.id}/entries`, {
				postedOn: today,
				amountCents: -1234567,
				description
			});
		paths.push(`/accounts/${account.id}`);
		accounts.push(account.id);
	}
	const transactions = page.getByRole('region', { name: 'Transactions' });
	for (const width of [320, 390, 430]) {
		await page.setViewportSize({ width, height: 800 });
		for (const path of paths) {
			await page.goto(path);
			await expect(transactions.getByText('-$12,345.67').first()).toBeVisible();
			const box = (await transactions.getByRole('table').boundingBox())!;
			expect.soft(box.x + box.width, `${path} at ${width}`).toBeLessThanOrEqual(width - 16);
		}
	}

	// An open row with a match to a long name, and the form of the + button.
	const long = await add('/api/v1/bills', {
		...bill,
		name: 'WWW.EXAMPLESUMMERHOUSE.COM insurance',
		firstOn: today,
		paidFromAccountId: accounts[2]
	});
	const rows = await ok<{ transactions: { id: number }[] }>(
		await page.request.get(`/api/v1/accounts/${accounts[2]}/transactions`)
	);
	const link = await page.request.post(`/api/v1/transactions/${rows.transactions[0]!.id}/links`, {
		headers: origin,
		data: { kind: 'bill', billId: long.id, scheduledOn: today }
	});
	expect(link.ok(), await link.text()).toBe(true);
	const wide = () => page.evaluate(() => document.documentElement.scrollWidth);
	for (const width of [320, 390]) {
		await page.setViewportSize({ width, height: 800 });
		await page.goto(`/accounts/${accounts[2]}`);
		await openRow(transactions, 'WWW.EXAMPLESUMMERHOUSE.COM insurance');
		await expect(transactions.getByText('Linked to', { exact: true })).toBeVisible();
		expect.soft(await wide(), `an open row at ${width}`).toBeLessThanOrEqual(width);
		await page.goto('/bills');
		await expect(page.getByRole('link', { name: /EXAMPLESUMMERHOUSE/ })).toBeVisible();
		expect.soft(await wide(), `Bills at ${width}`).toBeLessThanOrEqual(width);
	}
	await page.setViewportSize({ width: 320, height: 800 });
	await page.goto(`/accounts/${accounts[0]}`);
	await page.getByRole('button', { name: /^Add/ }).first().click();
	const popup = page.locator('dialog[open]');
	await expect(popup.getByLabel('Amount')).toBeVisible();
	const amount = (await popup.getByLabel('Amount').boundingBox())!;
	const around = (await popup.boundingBox())!;
	expect.soft(amount.x + amount.width).toBeLessThanOrEqual(around.x + around.width);
});

test('hidden accounts, alerts and warnings', async ({ page }, info) => {
	await signInNew(page, info, 'Hidden');
	const conn = await connect(page, true);
	await ok(await page.request.post(`/api/v1/connections/${conn}/sync`, { headers: origin }));
	const mine = await ok<Account[]>(await page.request.get('/api/v1/accounts?view=mine'));
	for (const a of mine) {
		await ok(
			await page.request.patch(`/api/v1/accounts/${a.id}`, {
				headers: origin,
				data: { hidden: true }
			})
		);
	}
	const card = mine.find((a) => a.name === 'Rewards Card')!;

	// With only hidden accounts, the landing page keeps Splits.
	await page.goto('/');
	await page.waitForURL((u) => u.pathname === '/splits');

	// The empty overview still lists the hidden accounts and what needs
	// attention.
	await page.goto('/overview');
	await expect(page.getByText('Every account you can see is hidden.')).toBeVisible();
	// Hidden rows carry a Hidden tag, in the Accounts table here and under
	// Current balance once an account shows.
	const hidden = page
		.getByRole('main')
		.locator('tbody tr')
		.filter({ has: page.getByText('Hidden', { exact: true }) });
	await expect(
		page.getByRole('region', { name: 'Accounts' }).locator('tbody').getByRole('row')
	).toHaveCount(mine.length);
	await expect(hidden).toHaveCount(mine.length);
	const cardRow = hidden.filter({ hasText: 'Rewards Card' });
	await expect(cardRow.getByText('Hidden', { exact: true })).toBeVisible();
	await expect(cardRow.getByText('-$1,284.10', { exact: true })).toBeVisible();

	// A bank error is an alert, by name on Overview; it opens Profile.
	await page
		.getByRole('region', { name: 'Alerts' })
		.locator('.prompt')
		.filter({ hasText: 'Sign in again at Example Credit Union.' })
		.getByRole('link', { name: 'Open', exact: true })
		.click();
	await page.waitForURL((u) => u.pathname === '/profile');

	// A kind to check is a warning. Its button opens the account with the
	// check open, once: the address then names the account alone.
	await page.goto('/suggestions');
	await page
		.getByRole('region', { name: 'Warnings' })
		.locator('.prompt')
		.filter({ hasText: 'Rewards Card' })
		.filter({ hasText: "Check this account's kind" })
		.getByRole('link', { name: 'Check', exact: true })
		.click();
	await page.waitForURL((u) => u.pathname === `/accounts/${card.id}` && u.search === '');
	await expect(page.getByRole('button', { name: 'Confirm kind' })).toBeVisible();
	await page.keyboard.press('Escape');

	// The owner shows the account again from the settings menu; the overview
	// counts it. A click on the shade around the menu closes it.
	const menuButton = page.getByRole('button', { name: 'Account menu' });
	await menuButton.click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const menu = page.getByRole('dialog', { name: 'Account Settings' });
	await expect(menu).toBeVisible();
	await expect(menuButton).toHaveAttribute('aria-expanded', 'true');
	await menu.getByRole('button', { name: 'Show account' }).click();
	await expect(menu.getByRole('button', { name: 'Hide account' })).toBeVisible();
	await page.mouse.click(5, page.viewportSize()!.height - 5);
	await expect(menu).toBeHidden();
	await expect(menuButton).toHaveAttribute('aria-expanded', 'false');

	// The X at the top right closes the menu list, and a confirmation opened
	// from Account Settings, without doing anything.
	await menuButton.click();
	const list = page.getByRole('dialog', { name: 'Account menu' });
	await list.getByRole('button', { name: 'Close' }).click();
	await expect(list).toBeHidden();
	await menuButton.click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	await menu.getByRole('button', { name: 'Remove account' }).click();
	const confirm = page.getByRole('dialog', { name: /^Remove/ });
	await expect(confirm.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await confirm.getByRole('button', { name: 'Close' }).click();
	await expect(confirm).toBeHidden();
	await expect(menu).toBeVisible();
	await menu.getByRole('button', { name: 'Close' }).click();
	await expect(menu).toBeHidden();
	await page.goto('/overview');
	const accounts = page.getByRole('region', { name: 'Critical Debt' });
	await expect(accounts.getByRole('row').filter({ hasText: 'Rewards Card' }).first()).toBeVisible();
	await expect(hidden).toHaveCount(mine.length - 1);
	await expect(hidden.getByText('Rewards Card')).toHaveCount(0);
	await page.goto('/');
	await page.waitForURL((u) => u.pathname === '/overview');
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
	const cash = page.getByRole('region', { name: 'Current balance' });
	await expect(cash.getByText('$250', { exact: true })).toHaveCount(2);
	// Sync now is on Accounts, not here.
	await expect(page.getByRole('button', { name: /^Sync now/ })).toHaveCount(0);

	await context.setOffline(true);
	await page.reload();
	await expect(cash.getByText('$250', { exact: true })).toHaveCount(2);
	await expect(page.getByRole('status').filter({ hasText: "You're offline" })).toHaveText(
		/^You're offline\. Showing what was saved at \d{1,2}:\d{2} (AM|PM)\. It may be out of date\.$/
	);
	await context.setOffline(false);

	// On Accounts, Sync now needs a connection.
	await openControlled(page, '/accounts');
	const syncNow = page.getByRole('button', { name: /^Sync now/ });
	await expect(syncNow).toBeEnabled();
	await context.setOffline(true);
	await page.reload();
	await expect(syncNow).toBeDisabled();
	await expect(syncNow).toHaveAccessibleDescription('Needs a connection');
	await context.setOffline(false);
	await expect(syncNow).toBeEnabled();
});

/** The day n days after the ISO day d (n may be negative). */
// The page's muted text colour, as the browser computes it.
async function mutedColor(page: Page): Promise<string> {
	return page.evaluate(() => {
		const probe = document.createElement('span');
		probe.style.color = 'var(--muted)';
		document.body.append(probe);
		const color = getComputedStyle(probe).color;
		probe.remove();
		return color;
	});
}

function addDays(d: string, n: number): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1, day + n)).toISOString().slice(0, 10);
}

/** "2026-12-04" as the page shows it by default: "Dec 4, 2026". */
function shortDay(d: string): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return short(y, m, day);
}

/** Adds a manual account through the API. */
async function manualAccount(
	request: APIRequestContext,
	name: string,
	kind: string,
	startingBalanceCents: number,
	startingOn: string
): Promise<Account> {
	return ok(
		await request.post('/api/v1/accounts', {
			headers: origin,
			data: { name, kind, startingBalanceCents, startingOn }
		})
	);
}

/** Adds a transaction manually through the API. */
async function entry(
	request: APIRequestContext,
	accountId: number,
	postedOn: string,
	amountCents: number,
	description: string
): Promise<{ id: number }> {
	return ok(
		await request.post(`/api/v1/accounts/${accountId}/entries`, {
			headers: origin,
			data: { postedOn, amountCents, description }
		})
	);
}

type Prediction = {
	onDay: string;
	balanceCents: number;
	lastConfirmedCents: number;
	lastConfirmedOn: string;
};

test.describe(() => {
	// The service worker answers GET requests, out of page.route's reach.
	test.use({ serviceWorkers: 'block' });

	test("an overdue payment's prompt opens its row", async ({ page }, info) => {
		await signInNew(page, info, 'Overdue prompt');
		const { today } = await me(page.request);
		const card = await manualAccount(page.request, 'Late card', 'card', -50000, today);
		const details = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
			headers: origin,
			data: { dueDay: 15, rateBp: 0, minPaymentCents: 3500 }
		});
		expect(details.ok(), await details.text()).toBe(true);
		// A new account has no past due dates, so the page is given an overdue
		// one.
		const due = addDays(today, -3);
		let handled = false;
		let settled = false;
		// The oldest due date, when the overdue one holds earlier ones.
		let since = '';
		// The payments that an undo moves, which pay the due date then.
		let moves: { postedOn: string; amountCents: number; yours: boolean; countsFor: string[] }[] =
			[];
		await page.route(/\/handled\//, async (route) => {
			const method = route.request().method();
			if (method === 'GET') return route.fulfill({ json: moves });
			handled = method === 'POST';
			await route.fulfill({ status: 204 });
		});
		await page.route(new RegExp(`/api/v1/accounts/${card.id}/due(\\?|$)`), (route) =>
			route.fulfill({
				json: [
					{
						accountId: card.id,
						accountName: 'Late card',
						kind: 'card',
						dueOn: due,
						amountCents: 3500,
						paidCents: !handled && moves.length ? 3500 : 0,
						covered: !handled && moves.length > 0,
						overdue: !handled && moves.length === 0,
						handled,
						...(since ? { overdueSince: since } : {}),
						...(!handled && moves.length ? { movable: true } : {}),
						...(settled ? { settled } : {}),
						predicted: false,
						sinceOn: addDays(due, -30),
						payoff: false
					}
				]
			})
		);

		await page.goto(`/accounts/${card.id}`);
		const prompt = page.locator('.prompt', {
			hasText: `The ${longDay(due)} payment is overdue`
		});
		await expect(prompt).toBeVisible();
		// Next due says since when it is overdue, with the red "!".
		const next = page.getByRole('list', { name: 'Key figures' }).getByRole('listitem').nth(1);
		await expect(next.getByRole('img', { name: 'Overdue' })).toHaveText('!');
		await expect(next).toContainText(`Overdue since ${longDay(due)}`);
		const review = prompt.getByRole('button', { name: 'Review', exact: true });
		await review.click();
		// Review opens Amounts due with the row's menu open.
		await page.waitForURL((u) => u.searchParams.get('tab') === 'due');
		const menu = page.getByRole('dialog', { name: `Actions for Due ${longDay(due)}` });
		await expect(menu.getByRole('button', { name: 'Paid another way', exact: true })).toBeVisible();
		await page.keyboard.press('Escape');
		// Already there, Review is greyed out.
		await expect(review).toBeDisabled();
		// The overdue amount has a red "!" before it.
		const row = page
			.getByRole('region', { name: 'Amounts due' })
			.getByRole('row')
			.filter({ hasText: `Due ${longDay(due)}` });
		await expect(row.locator('.needs')).toHaveText('!');
		await expect(row.getByRole('cell').nth(2)).toHaveText('Overdue');
		// From another tab it works again.
		await page
			.getByRole('navigation', { name: 'Account views' })
			.getByRole('link', { name: 'Transactions' })
			.click();
		await expect(review).toBeEnabled();

		// Paid another way, then its undo.
		await review.click();
		await menu.getByRole('button', { name: 'Paid another way', exact: true }).click();
		await expect(row.getByRole('cell').nth(2)).toHaveText('Paid another way');
		await expect(prompt).toHaveCount(0);
		const undo = row.getByRole('button', { name: 'Undo Paid another way' });
		await expect(undo).toBeFocused();
		await undo.click();
		await expect(row.getByRole('cell').nth(2)).toHaveText('Overdue');
		await expect(row.getByRole('button', { name: /^Actions for/ })).toBeFocused();

		// One that moves a payment asks first, and names it.
		const paid = addDays(today, -1);
		moves = [{ postedOn: paid, amountCents: 3500, yours: true, countsFor: [due] }];
		handled = true;
		await page.reload();
		await undo.click();
		const question = page.getByRole('dialog', { name: 'Undo Paid another way?' });
		await expect(question).toContainText(
			`Your ${longDay(paid)} payment then counts for ${longDay(due)}.`
		);
		await question.getByRole('button', { name: 'Cancel' }).click();
		await expect(undo).toBeFocused();
		await expect(row.getByRole('cell').nth(2)).toHaveText('Paid another way');
		await undo.click();
		await question.getByRole('button', { name: 'Undo', exact: true }).click();
		await expect(question).toHaveCount(0);
		await expect(row.getByRole('cell').nth(2)).toHaveText('Covered');
		const actions = row.getByRole('button', { name: /^Actions for/ });
		await expect(actions).toBeFocused();
		// It is paid now, so no prompt asks about it. The row still offers the way back.
		await expect(prompt).toHaveCount(0);
		await actions.click();
		await menu.getByRole('button', { name: 'Paid another way', exact: true }).click();
		await expect(row.getByRole('cell').nth(2)).toHaveText('Paid another way');

		// Once a group has settled its month, there is no undo.
		handled = true;
		settled = true;
		await page.reload();
		await expect(row).toContainText('Paid another way');
		await expect(row.getByRole('button')).toHaveCount(0);

		// One that holds earlier months says since when, everywhere.
		handled = settled = false;
		moves = [];
		since = addDays(today, -95);
		await page.reload();
		await expect(
			page.locator('.prompt', { hasText: `Payments are overdue since ${longDay(since)}` })
		).toBeVisible();
		await expect(next).toContainText(`Overdue since ${longDay(since)}`);
		await expect(row.getByRole('cell').nth(2)).toHaveText(`Overdue since ${longDay(since)}`);
	});
});

test('card due opens to its transactions', async ({ page }, info) => {
	await signInNew(page, info, 'Card due');
	const { today } = await me(page.request);
	const start = addDays(today, -40);
	const checking = await manualAccount(
		page.request,
		'Card due checking',
		'checking',
		100000,
		start
	);
	const card = await manualAccount(page.request, 'Due card', 'card', -50000, start);
	const details = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay: 15, rateBp: 0, minPaymentCents: 3500 }
	});
	expect(details.ok(), await details.text()).toBe(true);

	// A charge before the payment, the payment from checking, and a charge after it.
	await entry(page.request, card.id, addDays(today, -20), -3000, 'Old charge');
	const paid = addDays(today, -10);
	const payment = await entry(page.request, checking.id, paid, -20000, 'Card payment');
	const link = await page.request.post(`/api/v1/transactions/${payment.id}/links`, {
		headers: origin,
		data: { kind: 'payment', targetAccountId: card.id }
	});
	expect(link.ok(), await link.text()).toBe(true);
	await entry(page.request, card.id, addDays(today, -5), -4000, 'New charge');

	// The amount due on the overview opens the card at the last payment.
	await page.goto('/overview');
	await page
		.getByRole('region', { name: 'Due by date' })
		.getByRole('link', { name: /Due card/ })
		.click();
	await page.waitForURL((u) => u.pathname === `/accounts/${card.id}`);
	expect(new URL(page.url()).searchParams.get('since')).toBe(paid);
	await expect(page.getByRole('heading', { name: 'Due card', level: 1 })).toBeVisible();
	// The last payment is a key figure, with its day and account.
	const lastPaid = page.getByRole('list', { name: 'Key figures' }).getByRole('listitem').nth(2);
	await expect(lastPaid).toContainText('Last payment');
	await expect(lastPaid).toContainText('$200.00');
	await expect(lastPaid).toContainText(`${longDay(paid)}, from Card due checking`);

	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(list.getByText(`Since ${shortDay(paid)}`, { exact: true })).toBeVisible();
	await expect(transactionRow(list, 'New charge')).toBeVisible();
	await expect(list.getByText('Old charge')).toHaveCount(0);
	// The payment from checking shows among the card's transactions.
	const paymentRow = list.getByRole('row').filter({ hasText: 'Card payment' });
	await expect(paymentRow.getByText('From Card due checking')).toBeVisible();
	await expect(paymentRow.getByText('$200', { exact: true })).toBeVisible();
	await expect(paymentRow.getByText('Payment', { exact: true })).toBeVisible();

	// Show all lists the older charge too.
	await list.getByRole('link', { name: 'Show all' }).click();
	await expect(transactionRow(list, 'Old charge')).toBeVisible();
	await expect(transactionRow(list, 'New charge')).toBeVisible();

	// A card has two tabs; Promotions waits for a 0% promotion.
	const views = page.getByRole('navigation', { name: 'Account views' });
	await expect(views.getByRole('link')).toHaveText(['Transactions', 'Amounts due']);

	// The account screen's own amount due opens at the same day.
	await views.getByRole('link', { name: 'Amounts due' }).click();
	const due = page.getByRole('region', { name: 'Amounts due' });
	const item = due
		.getByRole('row')
		.filter({ has: page.getByRole('link', { name: /^Due / }) })
		.first();
	const when = await item.getByRole('link', { name: /^Due / }).textContent();
	await expect(item.getByRole('link', { name: /^Due / })).toHaveAttribute(
		'href',
		`/accounts/${card.id}?since=${paid}`
	);

	// A planned payment shows on its row and fills the field when changed.
	const actions = `Actions for ${when!.trim()}`;
	await due.getByRole('button', { name: actions }).click();
	await page
		.getByRole('dialog', { name: actions })
		.getByRole('button', { name: 'Plan a payment' })
		.click();
	const below = item.locator('xpath=following-sibling::tr[1]');
	await expect(below.getByRole('button', { name: 'Pay the full amount' })).toHaveCount(0);
	await below.getByLabel('Planned payment').fill('300');
	await below.getByRole('button', { name: 'Save plan' }).click();
	await expect(item.getByText('Planned payment $300')).toBeVisible();
	await expect(item.getByText('$300', { exact: true })).toBeVisible();
	await due.getByRole('button', { name: actions }).click();
	await page
		.getByRole('dialog', { name: actions })
		.getByRole('button', { name: 'Plan a payment' })
		.click();
	await expect(below.getByLabel('Planned payment')).toHaveValue('300.00');
	await below.getByRole('button', { name: 'Pay the full amount' }).click();
	await expect(item.getByText('Planned payment $300')).toHaveCount(0);

	// A checking account has no tabs.
	await page.goto(`/accounts/${checking.id}`);
	await expect(page.getByRole('heading', { name: 'Card due checking', level: 1 })).toBeVisible();
	await expect(page.getByRole('navigation', { name: 'Account views' })).toHaveCount(0);
	await expect(page.getByRole('heading', { name: 'Transactions', level: 2 })).toBeVisible();
});

test('confirm and adjust a prediction', async ({ page }, info) => {
	await signInNew(page, info, 'Prediction');
	const { today } = await me(page.request);
	const loan = await manualAccount(
		page.request,
		'Prediction loan',
		'loan',
		-500000,
		addDays(today, -70)
	);
	const details = await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
		headers: origin,
		data: { dueDay: 1, rateBp: 600, paymentCents: 20000, termMonths: 36 }
	});
	expect(details.ok(), await details.text()).toBe(true);
	const predictions = async () =>
		ok<Prediction[]>(await page.request.get(`/api/v1/accounts/${loan.id}/predictions`));
	const before = await predictions();
	expect(before.length).toBeGreaterThanOrEqual(2);

	// A prompt counts them; Review opens the list.
	await page.goto(`/accounts/${loan.id}`);
	// The Owed figure is an estimate until confirmed (Interest always is one).
	const owedFigure = page
		.getByRole('list', { name: 'Key figures' })
		.getByRole('listitem')
		.filter({ has: page.getByRole('term').filter({ hasText: /^Owed$/ }) });
	await expect(owedFigure.getByText('Estimate', { exact: true })).toBeVisible();
	await page
		.locator('.prompt')
		.filter({ hasText: `${before.length} predicted balances to confirm` })
		.getByRole('button', { name: 'Review' })
		.click();
	const region = page.getByRole('dialog', { name: 'Predictions' });
	const rows = region.getByRole('listitem');
	await expect(rows).toHaveCount(before.length);
	await expect(rows.first().getByText('Estimate', { exact: true })).toBeVisible();

	// Confirm stores the predicted value as it is.
	await rows.first().getByRole('button', { name: 'Confirm' }).click();
	await expect(rows).toHaveCount(before.length - 1);
	const after = await predictions();
	expect(after[0]!.lastConfirmedOn).toBe(before[0]!.onDay);
	expect(after[0]!.lastConfirmedCents).toBe(before[0]!.balanceCents);

	// Adjust the latest: the field starts at the prediction, in what is owed.
	const last = after[after.length - 1]!;
	const lastRow = rows.last();
	await lastRow.getByRole('button', { name: 'Adjust' }).click();
	const field = lastRow.getByLabel('Amount', { exact: true });
	const owed = -last.balanceCents;
	const asInput = `${Math.floor(owed / 100)}${owed % 100 ? '.' + String(owed % 100).padStart(2, '0') : ''}`;
	await expect(field).toHaveValue(asInput);
	await expect(lastRow.getByLabel('Balance is')).toHaveValue('owed');
	await field.fill('4500');
	await lastRow.getByRole('button', { name: 'Save' }).click();

	// No prediction is left, and the balance is the adjusted one.
	await expect(region.getByText('No predictions to confirm.')).toBeVisible();
	await page.keyboard.press('Escape');
	const figures = page.getByRole('list', { name: 'Key figures' });
	await expect(figures.getByText('$4,500.00', { exact: true })).toBeVisible();
	await expect(owedFigure.getByText('Estimate', { exact: true })).toHaveCount(0);
	await expect(page.getByText(/predicted balances? to confirm/)).toHaveCount(0);
});

test('share with view then edit', async ({ page, browser }, info) => {
	await signInNew(page, info, 'Share owner');
	const { today } = await me(page.request);
	const card = await manualAccount(page.request, 'Shared card', 'card', -10000, today);
	await entry(page.request, card.id, today, -4500, 'Dinner out');

	const otherContext = await browser.newContext();
	opened.push(otherContext);
	const other = await otherContext.newPage();
	const casey = await signInNew(other, info, 'Share Casey');

	// The owner shares with view rights. Sharing comes with the account, so
	// opening Account Settings asks the server for nothing more.
	await page.goto(`/accounts/${card.id}`);
	await expect(page.getByRole('heading', { name: 'Shared card', level: 1 })).toBeVisible();
	await page.waitForLoadState('networkidle');
	const asked: string[] = [];
	const onRequest = (r: { url(): string }) => {
		if (r.url().includes('/api/')) asked.push(r.url());
	};
	page.on('request', onRequest);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const sharing = page.getByRole('region', { name: 'Sharing' });
	await expect(sharing.getByText('Only you can see this account.')).toBeVisible();
	page.off('request', onRequest);
	expect(asked).toEqual([]);

	// Its title sits on the X's line.
	const settings = page.getByRole('dialog', { name: 'Account Settings' });
	const title = await settings.getByRole('heading', { name: 'Account Settings' }).boundingBox();
	const x = await settings.getByRole('button', { name: 'Close' }).boundingBox();
	expect(Math.abs(title!.y + title!.height / 2 - (x!.y + x!.height / 2))).toBeLessThanOrEqual(2);
	await sharing.getByLabel('Person').selectOption({ label: casey });
	await sharing.getByLabel('Rights', { exact: true }).selectOption('view');
	await sharing.getByRole('button', { name: 'Share' }).click();
	await expect(sharing.getByLabel(`Rights for ${casey}`)).toHaveValue('view');

	// With view, Casey reads and comments but edits nothing.
	await other.goto(`/accounts/${card.id}`);
	await expect(other.getByRole('heading', { name: 'Shared card', level: 1 })).toBeVisible();
	const transactions = other.getByRole('region', { name: 'Transactions' });
	const dinner = await openRow(transactions, 'Dinner out');
	const comments = dinner.getByRole('region', { name: 'Comments' });
	await comments.getByLabel('Comment').fill('Was this the birthday?');
	await comments.getByRole('button', { name: 'Add comment' }).click();
	await expect(comments.getByText('Was this the birthday?')).toBeVisible();
	await expect(dinner.getByRole('group', { name: 'Actions' })).toHaveCount(0);
	// Details, from the account menu, are read-only.
	await other.getByRole('button', { name: 'Account menu' }).click();
	await other.getByRole('button', { name: 'Details', exact: true }).click();
	const details = other.getByRole('dialog', { name: 'Details' }).getByRole('region', {
		name: 'Details'
	});
	await expect(details).toBeVisible();
	await expect(details.getByRole('button', { name: 'Edit details' })).toHaveCount(0);
	await other.keyboard.press('Escape');
	await expect(details).toBeHidden();
	await expect(other.getByRole('region', { name: 'Sharing' })).toHaveCount(0);
	await other.getByRole('button', { name: 'Account menu' }).click();
	await expect(other.getByRole('button', { name: 'Account Settings', exact: true })).toHaveCount(0);
	await expect(other.getByRole('button', { name: 'Account History', exact: true })).toBeVisible();
	await other.keyboard.press('Escape');
	await expect(other.getByRole('button', { name: 'Add transaction' })).toHaveCount(0);

	// A change the server refuses puts the select back.
	await page.route('**/api/v1/accounts/*/shares/*', (r) =>
		r.request().method() === 'PUT'
			? r.fulfill({
					status: 500,
					contentType: 'application/problem+json',
					body: JSON.stringify({ title: 'Internal Server Error', status: 500 })
				})
			: r.fallback()
	);
	await sharing.getByLabel(`Rights for ${casey}`).selectOption('edit');
	await expect(sharing.getByText('Sharing could not be changed. Try again.')).toBeVisible();
	await expect(sharing.getByLabel(`Rights for ${casey}`)).toHaveValue('view');
	await page.unroute('**/api/v1/accounts/*/shares/*');

	// The owner gives edit rights.
	await sharing.getByLabel(`Rights for ${casey}`).selectOption('edit');
	await expect(sharing.getByText(`${casey} can now edit.`)).toBeVisible();

	// With edit, Casey sets the details, but still cannot share or remove.
	await other.reload();
	await other.getByRole('button', { name: 'Account menu' }).click();
	await other.getByRole('button', { name: 'Details', exact: true }).click();
	await details.getByRole('button', { name: 'Edit details' }).click();
	await details.getByLabel('Due day').fill('12');
	await details.getByLabel('Interest rate').fill('19.99');
	await details.getByLabel('Minimum payment').fill('35');
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details.getByText('12th of each month', { exact: true })).toBeVisible();
	await expect(details.getByText('19.99%')).toBeVisible();
	await other.keyboard.press('Escape');
	await other.getByRole('button', { name: 'Account menu' }).click();
	await other.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const otherMenu = other.getByRole('dialog', { name: 'Account Settings' });
	await expect(otherMenu.getByLabel('Name in myFi')).toBeVisible();
	await expect(otherMenu.getByRole('region', { name: 'Sharing' })).toHaveCount(0);
	await expect(otherMenu.getByRole('button', { name: 'Remove account' })).toHaveCount(0);

	// The owner stops sharing; the button names the person.
	await sharing.getByRole('button', { name: `Stop sharing with ${casey}`, exact: true }).click();
	await expect(sharing.getByText('Only you can see this account.')).toBeVisible();
});

test('synced transaction has no edit control', async ({ page }, info) => {
	await signInNew(page, info, 'Synced row');
	const conn = await connect(page);
	await ok(await page.request.post(`/api/v1/connections/${conn}/sync`, { headers: origin }));
	const mine = await ok<Account[]>(await page.request.get('/api/v1/accounts?view=mine'));
	const checking = mine.find((a) => a.name === 'Everyday Checking')!;
	const { today } = await me(page.request);

	await page.goto(`/accounts/${checking.id}`);
	await expect(page.getByRole('heading', { name: 'Everyday Checking', level: 1 })).toBeVisible();

	// The bank sent only recent history, so the list ends with the balance
	// before it: $4,102.55 less the $1,800.00 and -$64.20 posted.
	const before = page.locator('tr.start');
	await expect(before.getByText('Balance before these', { exact: true })).toBeVisible();
	await expect(before.getByText('$2,366.75', { exact: true })).toBeVisible();

	// Under the name, one line: how long ago it synced (the exact time on
	// hover), then its tags, the bank among them. The bank's name for the
	// account would repeat the title, so it is left out.
	const about = page.locator('main header .about');
	await expect(about.locator('.status')).toHaveText('Synced just now');
	await expect(about.locator('.status time')).toHaveAttribute('title', /\d{1,2}:\d{2}/);

	// The account menu: the account's name and the X on one line, then its
	// choices as one list.
	await page.getByRole('button', { name: 'Account menu' }).click();
	const accountMenu = page.getByRole('dialog', { name: 'Account menu' });
	const head = accountMenu.locator('.head');
	await expect(head).toContainText('Everyday Checking');
	await expect(head.getByRole('button', { name: 'Close' })).toBeVisible();
	await expect(accountMenu.locator('.menu-list').getByRole('button').first()).toHaveText(
		'Account Settings'
	);
	await page.keyboard.press('Escape');
	await expect(
		about.getByRole('list', { name: 'About this account' }).getByRole('listitem')
	).toHaveText(['Checking', 'Example Bank'], { useInnerText: true });

	// The kind is a guess until the owner confirms it.
	const check = page.getByText("Check this account's kind");
	await page
		.locator('.prompt')
		.filter({ has: check })
		.getByRole('button', { name: 'Check', exact: true })
		.click();
	const kind = page.getByRole('dialog', { name: 'Account kind' });
	await expect(kind.getByText('myFi guessed this is a checking account.')).toBeVisible();
	await kind.getByRole('button', { name: 'Confirm kind' }).click();
	// Confirming closes the popup and takes the prompt away.
	await expect(kind).toBeHidden();
	await expect(check).toHaveCount(0);

	const list = page.getByRole('region', { name: 'Transactions' });
	const synced = transactionRow(list, 'Grocery Store');
	await expect(synced.getByText('-$64.20', { exact: true })).toBeVisible();
	const syncedOpen = await openRow(list, 'Grocery Store');
	await expect(syncedOpen.getByRole('region', { name: 'Comments' })).toBeVisible();
	await expect(syncedOpen.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);
	await expect(syncedOpen.getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0);
	const pending = transactionRow(list, 'Coffee Shop');
	await expect(pending.getByText('Pending', { exact: true })).toBeVisible();
	const pendingOpen = await openRow(list, 'Coffee Shop');
	await expect(pendingOpen.getByRole('region', { name: 'Comments' })).toBeVisible();
	await expect(pendingOpen.getByText('Not posted yet')).toBeVisible();
	await expect(pendingOpen.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);

	// A synced account takes expected rows, not manually added ones.
	await expect(page.getByRole('button', { name: 'Add transaction' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Add a bill or an expected deposit' }).click();
	const add = page.getByRole('region', { name: 'Add a bill or an expected deposit' });
	await add.getByLabel('Description').fill('Rent');
	await add.getByLabel('Amount').fill('1200');
	await add.getByLabel('Direction').selectOption('out');
	await add.getByLabel('Date').fill(addDays(today, 3));
	// Money out that has not happened is a bill.
	await add.getByRole('button', { name: 'Add bill' }).click();
	// Adding closes the + menu.
	await expect(add).toBeHidden();
	const expected = list.getByRole('row').filter({ hasText: 'Rent' });
	// An expected row is dimmed, and its tag sits before the amount.
	await expect(expected.getByRole('cell').nth(1)).toHaveCSS('color', await mutedColor(page));
	await expect(expected.getByRole('link', { name: 'Rent' })).toHaveCSS(
		'color',
		await mutedColor(page)
	);
	const amountCell = expected.getByRole('cell').nth(2);
	const tagBox = await amountCell.getByText('Expected', { exact: true }).boundingBox();
	const amountBox = await amountCell.getByText('-$1,200', { exact: true }).boundingBox();
	expect(
		tagBox!.x + tagBox!.width <= amountBox!.x || tagBox!.y + tagBox!.height <= amountBox!.y
	).toBe(true);
	await expect(expected.getByRole('cell').nth(1)).toHaveText('Rent');
	// The tag says what it means: on hover with a mouse, on keyboard focus,
	// and on a tap.
	const tag = expected.getByRole('button', { name: 'Expected', exact: true });
	const tip = page.getByRole('tooltip');
	const means =
		'An amount you expect on this date. It has not happened yet, so the balance does not include it.';
	if (info.project.name.startsWith('desktop')) {
		await tag.hover();
		await expect(tip).toHaveText(means);
		await page.mouse.move(0, 0);
		await expect(tip).toBeHidden();
	}
	await tag.click();
	await expect(tip).toHaveText(means);
	await expect(tag).toHaveAccessibleDescription(means);
	await page.keyboard.press('Escape');
	await expect(tip).toBeHidden();
	await expect(expected.getByText('-$1,200', { exact: true })).toBeVisible();
	// It is a due date of a bill, which changes on the bill: the row does not open.
	await expect(expected.getByRole('button', { name: /^Details for/ })).toHaveCount(0);
	// The tag of a row that opens does not open it.
	await pending.getByRole('button', { name: 'Pending', exact: true }).click();
	await expect(tip).toBeVisible();
	await expect(pending.getByRole('button', { name: /^Details for/ })).toHaveAttribute(
		'aria-expanded',
		'true'
	);
});

test('a manual account lists when it was added to myFi, last', async ({ page }, info) => {
	await signInNew(page, info, 'Added row');
	const { today } = await me(page.request);
	const acct = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Fuel card', kind: 'card', startingBalanceCents: -48219, startingOn: today }
		})
	);
	await page.goto(`/accounts/${acct.id}`);
	const table = page.getByRole('region', { name: 'Transactions' }).getByRole('table');
	// With no transactions, the list still shows the balance it was added with.
	const start = table.getByRole('row').filter({ hasText: 'Account added to myFi' });
	const cells = start.getByRole('cell');
	await expect(cells.nth(0)).toHaveText(longDay(today));
	await expect(cells.nth(1)).toHaveText('Account added to myFi');
	await expect(cells.nth(2)).toHaveText('-$482.19');
	// It is a balance, not a transaction: nothing opens it.
	await expect(start.getByRole('button')).toHaveCount(0);
	await ok(
		await page.request.post(`/api/v1/accounts/${acct.id}/entries`, {
			headers: origin,
			data: { description: 'Fuel', amountCents: -4000, postedOn: today }
		})
	);
	await page.reload();
	// A transaction comes before it.
	await expect(table.getByRole('row').last()).toContainText('Account added to myFi');
	await expect(table.getByRole('row').filter({ hasText: 'Fuel' }).first()).toBeVisible();
});

test('transactions show by count, month or finance day', async ({ page }, info) => {
	await signInNew(page, info, 'Show by');
	const { today } = await me(page.request);
	const start = addDays(today, -200);
	const acct = await manualAccount(page.request, 'Everyday', 'checking', 100000, start);
	for (let i = 0; i < 25; i++) await entry(page.request, acct.id, today, -100 - i, `Coffee ${i}`);
	const lastMonth = addDays(`${today.slice(0, 7)}-01`, -1);
	await entry(page.request, acct.id, lastMonth, -5000, 'Old boots');

	await page.goto(`/accounts/${acct.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const lines = list.getByRole('button', { name: /^Details for / });
	const showBy = (name: string) => list.getByRole('button', { name: `Show by ${name}` });
	const option = (name: string) =>
		list.getByRole('list', { name: 'Show by' }).getByRole('button', { name, exact: true });

	// Count, 20 a page, is how it starts.
	await expect(lines).toHaveCount(20);
	await list.getByRole('button', { name: 'Show more' }).click();
	await expect(lines).toHaveCount(26);
	const perPage = list.getByRole('textbox', { name: 'per page' });
	await perPage.fill('0');
	await perPage.press('Enter');
	await expect(list.getByText('Enter a number from 1 to 100.')).toBeVisible();
	await perPage.fill('5');
	await perPage.press('Enter');
	await expect(lines).toHaveCount(5);

	// Finance Day is no choice until finance days are set.
	await showBy('Count').click();
	await expect(option('Month')).toBeVisible();
	await expect(option('Finance Day')).toHaveCount(0);

	// Month opens on this month; each choice says what it does.
	await option('Month').focus();
	await expect(option('Month')).toHaveAccessibleDescription(/one month/);
	await option('Month').click();
	await expect(lines).toHaveCount(25);
	await expect(list.getByText('Old boots')).toHaveCount(0);
	await list.getByRole('button', { name: 'Earlier month' }).click();
	await expect(lines).toHaveCount(1);
	await expect(list.getByText('Old boots')).toBeVisible();
	await list.getByRole('button', { name: 'Back to current' }).click();
	await expect(lines).toHaveCount(25);

	// The finance day is today's: from today on. The choice stays after a reload.
	await ok(
		await page.request.put('/api/v1/me/finance-days', {
			headers: origin,
			data: { days: [Number(today.slice(8))] }
		})
	);
	await page.reload();
	await showBy('Month').click();
	await option('Finance Day').click();
	await expect(list.getByText(`${shortDay(today)} to`)).toBeVisible();
	await expect(lines).toHaveCount(25);
	await list.getByRole('button', { name: 'Earlier finance day' }).click();
	await expect(lines).toHaveCount(1);
	await page.reload();
	await expect(showBy('Finance Day')).toBeVisible();
	await expect(lines).toHaveCount(25);
});

test('transactions are a table', async ({ page }, info) => {
	await signInNew(page, info, 'Transaction table');
	const { today } = await me(page.request);
	const acct = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Jar', kind: 'savings', startingBalanceCents: 1000, startingOn: today }
		})
	);
	await ok(
		await page.request.post(`/api/v1/accounts/${acct.id}/entries`, {
			headers: origin,
			data: { description: 'Lemonade', amountCents: 1250, postedOn: today }
		})
	);
	await page.goto(`/accounts/${acct.id}`);
	const table = page.getByRole('region', { name: 'Transactions' }).getByRole('table');
	const row = table.getByRole('row').filter({ hasText: 'Lemonade' });
	// One line: the date, the name, the amount, and the arrow that opens it.
	const cells = row.getByRole('cell');
	await expect(cells.nth(0)).toHaveText(longDay(today));
	await expect(cells.nth(1)).toHaveText('Lemonade');
	await expect(cells.nth(2)).toHaveText('$12.50');
	await expect(row.getByRole('img', { name: 'Needs your answer' })).toHaveCount(0);
	await expect(row.getByRole('button', { name: /^Actions for/ })).toHaveCount(0);
	const arrow = row.getByRole('button', { name: `Details for Lemonade, ${longDay(today)}` });
	await expect(arrow).toHaveAttribute('aria-expanded', 'false');

	// A click anywhere on the line opens it: all it holds, its actions, and
	// its comments. Another click closes it.
	await cells.nth(1).click();
	await expect(arrow).toHaveAttribute('aria-expanded', 'true');
	const below = rowBelow(row);
	await expect(below.getByRole('term')).toHaveText(['Status']);
	await expect(below.getByRole('definition')).toHaveText(['Added manually']);
	await expect(below.getByRole('group', { name: 'Actions' }).getByRole('button')).toHaveText([
		'Link',
		'Mark as interest',
		'Edit',
		'Delete'
	]);
	await expect(below.getByRole('region', { name: 'Comments' })).toBeVisible();
	await cells.nth(1).click();
	await expect(arrow).toHaveAttribute('aria-expanded', 'false');
	await expect(table.getByRole('region', { name: 'Comments' })).toHaveCount(0);

	await rowAction(table, 'Lemonade', 'Edit');
	await expect(table.getByLabel('Description')).toHaveValue('Lemonade');
});

test('add a manual account and an entry', async ({ page }, info) => {
	const who = await signInNew(page, info, 'Manual account');
	const { today } = await me(page.request);

	// Without a bank, Accounts offers Connect bank, which opens Profile.
	await page.goto('/accounts');
	await expect(page.getByRole('main').locator('.dot')).toHaveCount(0);
	await expect(page.getByRole('link', { name: 'Connect bank' })).toHaveAttribute(
		'href',
		'/profile'
	);

	await page.goto('/overview');
	await page.getByRole('link', { name: 'Add a manual account' }).click();
	await page.waitForURL((u) => u.pathname === '/accounts/new');
	await page.getByLabel('Name').fill('Cash box');
	await page.getByLabel('Kind').selectOption('savings');
	await page.getByLabel('Starting balance').fill('250');
	// The starting balance closes yesterday, so today's entries count after it.
	await expect(page.getByLabel('Balance at the end of')).toHaveValue(addDays(today, -1));
	await page.getByRole('button', { name: 'Add account' }).click();
	await page.waitForURL((u) => /^\/accounts\/\d+$/.test(u.pathname));
	await expect(page.getByRole('heading', { name: 'Cash box', level: 1 })).toBeVisible();
	const balance = page
		.getByRole('list', { name: 'Key figures' })
		.getByRole('listitem')
		.filter({ has: page.getByRole('term').filter({ hasText: /^Balance$/ }) });
	await expect(balance.getByText('$250.00', { exact: true })).toBeVisible();

	// Money in raises the balance. The + menu holds the form, Repeat on Never.
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const add = page.getByRole('region', { name: 'Add a transaction' });
	await expect(add.getByLabel('Repeat')).toHaveValue('none');
	await expect(add.getByLabel('Repeat').locator('option:checked')).toHaveText('Never');
	await add.getByLabel('Description').fill('Bake sale');
	await add.getByLabel('Amount').fill('40');
	await add.getByLabel('Direction').selectOption('in');
	await add.getByLabel('Date').fill(today);
	await add.getByRole('button', { name: 'Add transaction' }).click();
	const list = page.getByRole('region', { name: 'Transactions' });
	const row = transactionRow(list, 'Bake sale');
	await expect(row.getByText('$40', { exact: true })).toBeVisible();
	await expect(balance.getByText('$290.00', { exact: true })).toBeVisible();

	// The same form dated after today adds an expected deposit instead.
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	await add.getByLabel('Description').fill('Book fair');
	await add.getByLabel('Amount').fill('15');
	await add.getByLabel('Direction').selectOption('in');
	await add.getByLabel('Date').fill(addDays(today, 5));
	await add.getByRole('button', { name: 'Add expected transaction' }).click();
	const later = transactionRow(list, 'Book fair');
	await expect(later.getByText('Expected', { exact: true })).toBeVisible();
	await expect(balance.getByText('$290.00', { exact: true })).toBeVisible();
	await rowAction(list, 'Book fair', 'Delete');
	await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
	await expect(list.getByText('Book fair')).toHaveCount(0);

	// A manually added row can be changed and removed.
	await rowAction(list, 'Bake sale', 'Edit');
	const editing = rowBelow(row);
	await expect(editing.getByLabel('Description')).toHaveValue('Bake sale');
	await editing.getByLabel('Amount').fill('45');
	await editing.getByRole('button', { name: 'Save' }).click();
	await expect(row.getByText('$45', { exact: true })).toBeVisible();
	await expect(balance.getByText('$295.00', { exact: true })).toBeVisible();
	await rowAction(list, 'Bake sale', 'Delete');
	await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
	await expect(list.getByText('Bake sale')).toHaveCount(0);
	await expect(balance.getByText('$250.00', { exact: true })).toBeVisible();

	// History, from the account menu, lists each change, newest first.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account History', exact: true }).click();
	const history = page.getByRole('region', { name: 'Account History' });
	await expect(history.getByRole('listitem')).toHaveText([
		/Removed\s+Bake sale/,
		/Changed\s+Bake sale/,
		/Removed\s+Book fair\s+Expected transaction/,
		/Added\s+Book fair\s+Expected transaction/,
		/Added\s+Bake sale/,
		/Added\s+Cash box/
	]);
	const changed = changeLine(history, 'Changed Bake sale');
	await expect(changed).toContainText('Amount from $40 to $45');
	await expect(changed).toContainText(who);

	// Removing the account says what happens, then returns to the overview.
	await page.keyboard.press('Escape');
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	await page.getByRole('button', { name: 'Remove account' }).click();
	const dialog = page.getByRole('dialog').filter({ hasText: 'linked to split bills' });
	await expect(dialog.getByText(/linked to split bills stay on their bills/)).toBeVisible();
	await dialog.getByRole('button', { name: 'Remove' }).click();
	await page.waitForURL((u) => u.pathname === '/overview');
	await expect(
		page.getByText('You have no accounts yet, and none are shared with you.')
	).toBeVisible();
});

test('start an overdrawn account and a card in credit', async ({ page }, info) => {
	await signInNew(page, info, 'Flipped start');
	const { today } = await me(page.request);

	await page.goto('/accounts/new');
	await page.getByLabel('Name').fill('Overdrawn checking');
	await page.getByLabel('Starting balance').fill('40.25');
	await page.getByLabel('Balance is').selectOption({ label: 'Overdrawn' });
	await page.getByRole('button', { name: 'Add account' }).click();
	await page.waitForURL((u) => /^\/accounts\/\d+$/.test(u.pathname));
	const figures = page.getByRole('list', { name: 'Key figures' });
	const balance = figures
		.getByRole('listitem')
		.filter({ has: page.getByRole('term').filter({ hasText: /^Balance$/ }) });
	await expect(balance.getByText('-$40.25', { exact: true })).toBeVisible();

	// An entry on today's default date moves the balance at once.
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const add = page.getByRole('region', { name: 'Add a transaction' });
	await expect(add.getByLabel('Date')).toHaveValue(today);
	await add.getByLabel('Description').fill('Deposit');
	await add.getByLabel('Amount').fill('100');
	await add.getByLabel('Direction').selectOption('in');
	await add.getByRole('button', { name: 'Add transaction' }).click();
	await expect(balance.getByText('$59.75', { exact: true })).toBeVisible();

	await page.goto('/accounts/new');
	await page.getByLabel('Name').fill('Card in credit');
	await page.getByLabel('Kind').selectOption('card');
	await page.getByLabel('Starting balance').fill('12');
	await page.getByLabel('Balance is').selectOption({ label: 'A credit' });
	await page.getByRole('button', { name: 'Add account' }).click();
	await page.waitForURL((u) => /^\/accounts\/\d+$/.test(u.pathname));
	// A card in credit owes a negative amount.
	await expect(page.getByRole('heading', { name: 'Card in credit', level: 1 })).toBeVisible();
	const owed = figures
		.getByRole('listitem')
		.filter({ has: page.getByRole('term').filter({ hasText: /^Owed$/ }) });
	await expect(owed.getByText('-$12.00', { exact: true })).toBeVisible();
});

test('one button fills in a payment of all a card owes', async ({ page }, info) => {
	await signInNew(page, info, 'Pay off');
	const { today } = await me(page.request);
	const card = await manualAccount(page.request, 'Store card', 'card', -128410, addDays(today, -5));
	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const add = page.getByRole('region', { name: 'Add a transaction' });
	const fill = add.getByRole('button', { name: 'Fill in the $1,284.10 owed' });
	await fill.click();
	await expect(add.getByLabel('Description')).toHaveValue('Payment');
	await expect(add.getByLabel('Amount')).toHaveValue('1284.10');
	await expect(add.getByLabel('Direction')).toHaveValue('in');

	// A description already typed stays.
	await add.getByLabel('Description').fill('Finance day payment');
	await fill.click();
	await expect(add.getByLabel('Description')).toHaveValue('Finance day payment');
	await add.getByRole('button', { name: 'Add transaction' }).click();
	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(transactionRow(list, 'Finance day payment')).toContainText('$1,284.10');

	// Nothing is owed now, so there is nothing to fill in.
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	await expect(add.getByLabel('Amount')).toBeVisible();
	await expect(add.getByRole('button', { name: /^Fill in/ })).toHaveCount(0);
});

test('a payment from another account adds and links both sides', async ({ page }, info) => {
	await signInNew(page, info, 'Two sides');
	const { today } = await me(page.request);
	const start = addDays(today, -5);
	const card = await manualAccount(page.request, 'Store card', 'card', -48219, start);
	const cash = await manualAccount(page.request, 'House cash', 'checking', 100000, start);
	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const add = page.getByRole('region', { name: 'Add a transaction' });
	await expect(add.getByLabel('To account')).toBeVisible();
	await add.getByRole('button', { name: 'Fill in the $482.19 owed' }).click();
	const from = add.getByLabel('From account');
	await expect(from.getByRole('option')).toHaveText(['None', 'House cash']);

	// An expected transaction has no other side.
	await add.getByLabel('Date').fill(addDays(today, 3));
	await expect(from).toHaveCount(0);
	await add.getByLabel('Date').fill(today);
	await from.selectOption({ label: 'House cash' });
	await add.getByRole('button', { name: 'Add transaction' }).click();

	const list = page.getByRole('region', { name: 'Transactions' });
	const paid = transactionRow(list, 'Payment');
	await expect(paid).toContainText('$482.19');
	await expect(paid.getByText('Transfer', { exact: true })).toBeVisible();

	await page.goto(`/accounts/${cash.id}`);
	const out = transactionRow(list, 'Payment');
	await expect(out).toContainText('-$482.19');
	await expect(out.getByText('Payment', { exact: true }).first()).toBeVisible();
	const after = await ok<(Account & { balanceCents: number })[]>(
		await page.request.get('/api/v1/accounts?view=mine')
	);
	expect(after.find((a) => a.id === card.id)!.balanceCents).toBe(0);
	expect(after.find((a) => a.id === cash.id)!.balanceCents).toBe(51781);
});

test('a payment from a synced account is expected there until the bank reports it', async ({
	page
}, info) => {
	await signInNew(page, info, 'Synced side');
	const { today } = await me(page.request);
	const conn = await connect(page);
	await ok(await page.request.post(`/api/v1/connections/${conn}/sync`, { headers: origin }));
	const mine = await ok<(Account & { kind: string })[]>(
		await page.request.get('/api/v1/accounts?view=mine')
	);
	const checking = mine.find((a) => a.kind === 'checking')!;
	const card = await manualAccount(page.request, 'Store card', 'card', -48219, addDays(today, -5));
	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const add = page.getByRole('region', { name: 'Add a transaction' });
	await add.getByRole('button', { name: 'Fill in the $482.19 owed' }).click();
	await add.getByLabel('Description').fill('Store card payoff');
	await add.getByLabel('From account').selectOption(String(checking.id));
	await add.getByRole('button', { name: 'Add transaction' }).click();
	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(transactionRow(list, 'Store card payoff')).toContainText('$482.19');

	await page.goto(`/accounts/${checking.id}`);
	const expected = transactionRow(list, 'Store card payoff');
	await expect(expected).toContainText('-$482.19');
	await expect(expected.getByText('Expected', { exact: true })).toBeVisible();
});

test('the accounts screen groups accounts by kind', async ({ page }, info) => {
	await signInNew(page, info, 'Account list');
	const conn = await connect(page);
	await ok(await page.request.post(`/api/v1/connections/${conn}/sync`, { headers: origin }));
	const mine = await ok<Account[]>(await page.request.get('/api/v1/accounts?view=mine'));
	const card = mine.find((a) => a.name === 'Rewards Card')!;
	await ok(
		await page.request.patch(`/api/v1/accounts/${card.id}`, {
			headers: origin,
			data: { hidden: true }
		})
	);

	const { today } = await me(page.request);
	await manualAccount(page.request, 'Family loan', 'loan', -50000, today);

	await page.goto('/accounts');
	await expect(page.getByRole('heading', { name: 'Accounts', level: 1 })).toBeVisible();

	// One table per kind present, in order, each heading with its total.
	const tables = page.getByRole('main').getByRole('table');
	await expect(tables.locator('thead th:first-child')).toHaveText(['Cash', 'Loans', 'Hidden']);
	const rows = (name: string) =>
		page.getByRole('region', { name }).locator('tbody').getByRole('row');

	// Each account's tags give its kind and whether it is synced or manual.
	await expect(
		rows('Loans')
			.filter({ hasText: 'Family loan' })
			.getByRole('list', { name: 'Tags' })
			.getByRole('listitem')
	).toHaveText(['Loan', 'Manual'], { useInnerText: true });
	await expect(
		page.getByRole('region', { name: 'Loans' }).getByRole('columnheader', { name: '-$500' })
	).toBeVisible();
	await expect(
		rows('Cash')
			.filter({ hasText: 'Everyday Checking' })
			.getByRole('list', { name: 'Tags' })
			.getByRole('listitem')
	).toHaveText(['Checking', 'Synced'], { useInnerText: true });

	// Checking and savings are the cash; the hidden card is under Hidden only.
	await expect(rows('Cash')).toHaveCount(3);
	const savings = rows('Cash').filter({ hasText: 'Rainy Day Savings' });
	await expect(savings.getByText('$1,000', { exact: true })).toBeVisible();
	await expect(page.getByRole('region', { name: 'Credit cards' })).toHaveCount(0);
	const cardRow = rows('Hidden').filter({ hasText: 'Rewards Card' });
	await expect(cardRow.getByText('-$1,284.10', { exact: true })).toBeVisible();

	// Nothing is shared with this person, so Personal and Shared stay away.
	// Personal is still in the address, with its switch back to Shared.
	await expect(page.getByRole('navigation', { name: 'View' })).toHaveCount(0);
	await page.goto('/accounts?view=mine');
	await expect(
		page.getByRole('navigation', { name: 'View' }).getByRole('link', { name: 'Personal' })
	).toHaveAttribute('aria-current', 'page');
	await expect(rows('Cash')).toHaveCount(3);

	// An account opens its screen, and the sidebar lists it under Accounts, current.
	await savings.getByRole('link', { name: 'Rainy Day Savings' }).click();
	await page.waitForURL((u) => /^\/accounts\/\d+$/.test(u.pathname));
	if (info.project.name.startsWith('desktop')) {
		const nav = page.getByRole('navigation', { name: 'Main' });
		await expect(nav.getByRole('link', { name: 'Rainy Day Savings', exact: true })).toHaveAttribute(
			'aria-current',
			'page'
		);
	}

	// The header holds the bank sync: a status with how long ago it ran, and
	// the button, which says when it can run again.
	await page.goto('/accounts');
	await expect(page.getByRole('main').locator('header .status')).toHaveText('Synced just now');
	// The button has the date too when the next run is after midnight.
	await expect(
		page.getByRole('button', { name: /^Next at .*\d{1,2}:\d{2} [AP]M$/ })
	).toBeDisabled();
	await expect(page.getByText(/^Available again at /)).toHaveCount(0);

	// Add account opens the form for a manual account.
	await page.getByRole('link', { name: 'Add account' }).click();
	await page.waitForURL((u) => u.pathname === '/accounts/new');
});

test('a link to the bank, and a saved login page', async ({ page }, info) => {
	await signInNew(page, info, 'Bank link');
	const conn = await connect(page);
	await ok(await page.request.post(`/api/v1/connections/${conn}/sync`, { headers: origin }));
	const mine = await ok<Account[]>(await page.request.get('/api/v1/accounts?view=mine'));
	const everyday = mine.find((a) => a.name === 'Everyday Checking')!;

	// Without a saved login page, the link is the website SimpleFIN sent.
	await page.goto(`/accounts/${everyday.id}`);
	const site = page.getByRole('link', { name: 'Bank website' });
	await expect(site).toHaveAttribute('href', 'https://bank.example');
	await expect(site).toHaveAttribute('target', '_blank');

	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const settings = page.getByRole('dialog', { name: 'Account Settings' });
	const field = settings.getByLabel('Login page');
	const save = settings.getByRole('button', { name: 'Save login page' });
	await field.fill('http://bank.example/login');
	await save.click();
	await expect(settings.getByRole('alert')).toContainText('starts with https://');
	await field.fill('bank.example/login');
	await save.click();
	await expect(settings.getByText('Login page saved.')).toBeVisible();
	await expect(field).toHaveValue('https://bank.example/login');
	await page.keyboard.press('Escape');
	await expect(page.getByRole('link', { name: 'Log in' })).toHaveAttribute(
		'href',
		'https://bank.example/login'
	);
	await expect(site).toHaveCount(0);
});
