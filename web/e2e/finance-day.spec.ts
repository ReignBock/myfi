import type { APIRequestContext, BrowserContext, Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { changeLine } from './history';
import { longDay, openRow, rowAction, rowBelow, signInNew, transactionRow } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as people of its own, named for the test and the
// project, so finance days, accounts and panels never meet another
// project's. Accounts are manual, made through the API.

const opened: BrowserContext[] = [];
test.afterEach(async () => {
	await Promise.all(opened.splice(0).map((c) => c.close()));
});

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** "2026-12-04" as the page shows it by default: "Dec 4, 2026". */
function shownDay(d: string): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return `${months[m - 1]} ${day}, ${y}`;
}

function addDays(d: string, n: number): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1, day + n)).toISOString().slice(0, 10);
}

const dayOf = (d: string) => Number(d.slice(8, 10));

async function me(request: APIRequestContext): Promise<{ person: { id: number }; today: string }> {
	return ok(await request.get('/api/v1/me'));
}

/** Checks a request that answers with no body went through. */
async function done(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<void> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
}

async function setFinanceDays(request: APIRequestContext, days: number[]) {
	await ok(await request.put('/api/v1/me/finance-days', { headers: origin, data: { days } }));
}

async function manualAccount(
	request: APIRequestContext,
	name: string,
	kind: string,
	startingBalanceCents: number,
	startingOn: string
): Promise<{ id: number }> {
	return ok(
		await request.post('/api/v1/accounts', {
			headers: origin,
			data: { name, kind, startingBalanceCents, startingOn }
		})
	);
}

/** Signs someone new in on a second browser context. */
async function other(
	browser: import('@playwright/test').Browser,
	info: import('@playwright/test').TestInfo,
	name: string
): Promise<{ page: Page; name: string }> {
	const context = await browser.newContext();
	opened.push(context);
	const page = await context.newPage();
	return { page, name: await signInNew(page, info, name) };
}

test('finance day shows the four steps', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day steps');
	const { today } = await me(page.request);

	// Without finance days the page asks for them and shows nothing else.
	await page.goto('/finance-day');
	await expect(page.getByText('Set your finance days first.', { exact: false })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Set your finance days in Profile' })).toBeVisible();
	await expect(page.getByRole('region', { name: 'Personal' })).toHaveCount(0);

	await setFinanceDays(page.request, [dayOf(today)]);

	// With finance days but no accounts, the page says so and links to adding one.
	await page.reload();
	await expect(page.getByText('No accounts yet.')).toBeVisible();
	await expect(page.getByRole('link', { name: 'Add a manual account' })).toBeVisible();

	// A day past the upcoming finance day has no screen yet, and offers the
	// way back.
	await page.goto(`/finance-day?on=${addDays(today, 100)}`);
	await expect(page.getByText('That day comes after your next finance day.')).toBeVisible();
	await expect(page.getByRole('link', { name: 'Open the current finance day' })).toBeVisible();

	await manualAccount(page.request, 'Steps checking', 'checking', 100000, addDays(today, -40));

	// The overview's heading opens the current finance day.
	await page.goto('/overview');
	await page
		.getByRole('region', { name: 'Allocated on finance day' })
		.getByRole('link', { name: 'Allocated on finance day' })
		.click();
	await expect(page).toHaveURL(/\/finance-day$/);
	await expect(
		page.getByRole('heading', { level: 1, name: `Finance day, ${shownDay(today)}` })
	).toBeVisible();

	// One panel: no tabs. Its accounts are the note under the title.
	const mine = page.getByRole('region', { name: 'Personal', exact: true });
	await expect(page.getByRole('navigation', { name: 'Panels' })).toHaveCount(0);
	// With one panel there are no tabs, and no list of its accounts.
	await expect(page.getByRole('list', { name: 'Accounts in this tab' })).toHaveCount(0);
	await expect(mine.getByRole('heading', { level: 2 })).toHaveText([
		'Since the last finance day',
		'Pay before the next finance day',
		'Look-ahead'
	]);

	// The figures: what is left after this finance day, and the lowest point.
	const figures = mine.getByRole('list', { name: 'Key figures' });
	await expect(figures.locator('dfn')).toHaveText(
		[/^After this finance day\s*\?$/, /^Lowest point\s*\?$/],
		{
			useInnerText: true
		}
	);
	const lowest = figures.getByRole('listitem').filter({ hasText: 'Lowest point' });
	await expect(lowest.getByText('$1,000.00', { exact: true })).toBeVisible();
	await expect(lowest.getByText(shownDay(today), { exact: true })).toBeVisible();

	// Since the last finance day is a table: the period, then In, Out,
	// Spending Budget and Bills.
	const review = mine.getByRole('region', { name: 'Since the last finance day' });
	await expect(
		review.getByText(`${shownDay(addDays(today, -1))}`, { exact: false }).first()
	).toBeVisible();
	await expect(review.getByRole('row')).toHaveCount(5);
	await expect(review.getByRole('button', { name: 'In', exact: true })).toBeVisible();
	await expect(
		mine.getByRole('region', { name: 'Pay before the next finance day' }).getByRole('table')
	).toHaveCount(0);

	// Panel settings and History open from the panel's menu.
	await page.getByRole('button', { name: 'Panel menu' }).click();
	const menu = page.getByRole('dialog', { name: 'Panel menu' });
	for (const item of ['Panel settings', 'History']) {
		await expect(menu.getByRole('button', { name: item, exact: true })).toBeVisible();
	}
	await menu.getByRole('button', { name: 'Panel settings', exact: true }).click();
	const settings = page.getByRole('dialog', { name: 'Panel settings' });
	await expect(settings.getByText('Not set')).toBeVisible();
	await expect(settings.getByRole('button', { name: 'Edit' })).toBeVisible();
	await page.keyboard.press('Escape');

	// The arrows open the upcoming finance day, with figures of its own, and
	// Back to current returns.
	const days = page.getByRole('navigation', { name: 'Finance days' });
	const dayTag = page.getByRole('list', { name: 'Finance day', exact: true });
	await expect(dayTag).toHaveText('Current', { useInnerText: true });
	await expect(days.getByRole('link', { name: 'Back to current' })).toHaveCount(0);
	await days.getByRole('link', { name: /^Later finance day, / }).click();
	await expect(dayTag).toHaveText('Upcoming', { useInnerText: true });
	await expect(figures.locator('dfn')).toHaveText([/^Balance on /, 'To pay']);
	await expect(review.getByText(/, so far$/)).toBeVisible();
	await expect(mine.getByRole('region', { name: 'Look-ahead' })).toHaveCount(0);
	await expect(days.getByRole('link', { name: /^Later/ })).toHaveCount(0);
	await days.getByRole('link', { name: 'Back to current' }).click();
	await expect(dayTag).toHaveText('Current', { useInnerText: true });

	// An earlier finance day is read-only and has no look-ahead.
	await days.getByRole('link', { name: /^Earlier finance day, / }).click();
	await expect(dayTag).toHaveText('Past', { useInnerText: true });
	await expect(mine.getByRole('region', { name: 'Look-ahead' })).toHaveCount(0);
	await expect(mine.getByRole('list', { name: 'Key figures' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Panel menu' }).click();
	await page
		.getByRole('dialog', { name: 'Panel menu' })
		.getByRole('button', { name: 'Panel settings' })
		.click();
	await expect(
		page.getByRole('dialog', { name: 'Panel settings' }).getByRole('button', { name: 'Edit' })
	).toHaveCount(0);
});

test('confirming a balance on the finance day updates it', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day confirm');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(today)]);
	const loan = await manualAccount(
		page.request,
		'Confirm loan',
		'loan',
		-500000,
		addDays(today, -70)
	);
	await done(
		await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
			headers: origin,
			data: { dueDay: 1, rateBp: 600, paymentCents: 20000, termMonths: 36 }
		})
	);
	type Prediction = {
		onDay: string;
		balanceCents: number;
		lastConfirmedOn: string;
		lastConfirmedCents: number;
	};
	const predictions = async () =>
		ok<Prediction[]>(await page.request.get(`/api/v1/accounts/${loan.id}/predictions`));
	const before = await predictions();
	expect(before.length).toBeGreaterThanOrEqual(2);

	// A prompt counts the balances to confirm; Review opens them.
	await page.goto('/finance-day');
	const mine = page.getByRole('region', { name: 'Personal', exact: true });
	await expect(mine.getByText(`${before.length} balances to confirm`)).toBeVisible();
	await mine.getByRole('button', { name: 'Review' }).click();
	const step = page.getByRole('dialog', { name: 'Confirm balances' });
	const rows = step.getByRole('listitem');
	await expect(rows).toHaveCount(before.length);
	await expect(rows.first().getByText('Confirm loan')).toBeVisible();
	await expect(rows.first().getByText('Estimate', { exact: true })).toBeVisible();

	await rows.first().getByRole('button', { name: 'Confirm' }).click();
	await expect(rows).toHaveCount(before.length - 1);
	// Focus stays in the popup when the row goes, and the count follows.
	await expect(step).toBeFocused();
	await expect(mine.getByText(`${before.length - 1} balance`)).toBeVisible();
	const after = await predictions();
	expect(after[0]!.lastConfirmedOn).toBe(before[0]!.onDay);
	expect(after[0]!.lastConfirmedCents).toBe(before[0]!.balanceCents);
});

test('setting a Spending Budget shows spending against it', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day spending');
	const { today } = await me(page.request);
	// The last finance day was 20 days ago, so a budget set now
	// applies from it.
	const earlier = addDays(today, -20);
	await setFinanceDays(page.request, [dayOf(earlier)]);
	const checking = await manualAccount(
		page.request,
		'Spending checking',
		'checking',
		100000,
		addDays(today, -40)
	);
	await ok(
		await page.request.post(`/api/v1/accounts/${checking.id}/entries`, {
			headers: origin,
			data: { postedOn: addDays(today, -1), amountCents: -4500, description: 'Groceries' }
		})
	);

	await page.goto('/finance-day');
	const mine = page.getByRole('region', { name: 'Personal', exact: true });
	await page.getByRole('button', { name: 'Panel menu' }).click();
	await page
		.getByRole('dialog', { name: 'Panel menu' })
		.getByRole('button', { name: 'Panel settings' })
		.click();
	const settings = page.getByRole('dialog', { name: 'Panel settings' });
	await expect(settings.getByText('Not set')).toBeVisible();
	await settings.getByRole('button', { name: 'Edit' }).click();
	await settings.getByLabel('Spending Budget per period').fill('700');
	await settings.getByLabel('Default paying account').selectOption({ label: 'Spending checking' });
	await settings.getByRole('button', { name: 'Save' }).click();
	await expect(settings.getByText('$700 per period')).toBeVisible();
	await expect(settings.getByText('Spending checking')).toBeVisible();

	// A second finance day today closes the period that started 20 days ago:
	// today's finance day reviews it against the amount set for it.
	await setFinanceDays(page.request, [dayOf(earlier), dayOf(today)]);
	await page.reload();
	const review = mine.getByRole('region', { name: 'Since the last finance day' });
	const spending = review.getByRole('row').filter({ hasText: 'Spending' });
	await expect(spending.getByText('of $700, $655 left', { exact: true })).toBeVisible();
	await expect(spending.getByRole('cell', { name: '$45', exact: true })).toBeVisible();
	await spending.getByRole('button', { name: 'Spending Budget' }).click();
	await expect(
		page.getByRole('dialog', { name: 'Spending Budget' }).getByText('Groceries')
	).toBeVisible();
});

test('a view-only person cannot edit a shared panel', async ({ page, browser }, info) => {
	const owner = await signInNew(page, info, 'Panel owner');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(today)]);
	const joint = await manualAccount(
		page.request,
		'Joint checking',
		'checking',
		250000,
		addDays(today, -10)
	);

	const viewer = await other(browser, info, 'Panel viewer');
	const viewerMe = await me(viewer.page.request);
	await setFinanceDays(viewer.page.request, [dayOf(today)]);
	await done(
		await page.request.put(`/api/v1/accounts/${joint.id}/shares/${viewerMe.person.id}`, {
			headers: origin,
			data: { rights: 'view' }
		})
	);

	// Yesterday the joint account paid $90 that matches a split bill of the
	// two, and moved $500 to the owner's savings. Neither is linked.
	const yesterday = addDays(today, -1);
	const group = await ok<{ id: number }>(
		await page.request.post('/api/v1/groups', {
			headers: origin,
			data: { name: `Panel group ${info.project.name}${info.retry ? ` retry ${info.retry}` : ''}` }
		})
	);
	await ok(
		await page.request.post(`/api/v1/groups/${group.id}/members`, {
			headers: origin,
			data: { personId: viewerMe.person.id }
		})
	);
	const { person: ownerPerson } = await me(page.request);
	const billType = await ok<{ id: number }>(
		await page.request.post(`/api/v1/groups/${group.id}/bill-types`, {
			headers: origin,
			data: {
				name: 'Internet',
				portions: [
					{ personId: ownerPerson.id, bp: 5000 },
					{ personId: viewerMe.person.id, bp: 5000 }
				]
			}
		})
	);
	await ok(
		await page.request.post(`/api/v1/groups/${group.id}/bills`, {
			headers: origin,
			data: {
				billTypeId: billType.id,
				payee: 'Internet Co',
				payerId: ownerPerson.id,
				date: yesterday,
				actualCents: 9000
			}
		})
	);
	const savings = await manualAccount(
		page.request,
		'Owner savings',
		'savings',
		10000,
		addDays(today, -10)
	);
	const entry = async (accountId: number, amountCents: number, description: string) =>
		ok(
			await page.request.post(`/api/v1/accounts/${accountId}/entries`, {
				headers: origin,
				data: { postedOn: yesterday, amountCents, description }
			})
		);
	await entry(joint.id, -9000, 'INTERNET CO');
	await entry(joint.id, -50000, 'To savings');
	await entry(savings.id, 50000, 'From joint');

	// One tab per panel, Personal first and open with no ?tab=. The owner can
	// change the shared panel and link both.
	await page.goto('/finance-day');
	const panels = page.getByRole('navigation', { name: 'Panels' });
	await expect(panels.getByRole('link')).toHaveText(['Personal', `Shared with ${viewer.name}`]);
	await expect(panels.getByRole('link', { name: 'Personal' })).toHaveAttribute(
		'aria-current',
		'page'
	);
	await panels.getByRole('link', { name: `Shared with ${viewer.name}` }).click();
	await expect(page).toHaveURL(/[?&]tab=/);
	const ownersPanel = page.getByRole('region', { name: `Shared with ${viewer.name}`, exact: true });
	await expect(
		page.getByRole('list', { name: 'Accounts in this tab' }).getByRole('link')
	).toHaveText(['Joint checking']);
	await expect(ownersPanel.getByRole('button', { name: 'Link to the bill' })).toBeVisible();
	await expect(ownersPanel.getByRole('button', { name: 'Link as a transfer' })).toBeVisible();
	const menuItem = async (p: typeof page, item: string) => {
		await p.getByRole('button', { name: 'Panel menu' }).click();
		await p
			.getByRole('dialog', { name: 'Panel menu' })
			.getByRole('button', { name: item, exact: true })
			.click();
		return p.getByRole('dialog', { name: item });
	};
	await expect(
		(await menuItem(page, 'Panel settings')).getByRole('button', { name: 'Edit' })
	).toBeVisible();
	await page.keyboard.press('Escape');

	// The viewer sees it, with no way to change it.
	await viewer.page.goto('/finance-day');
	await viewer.page
		.getByRole('navigation', { name: 'Panels' })
		.getByRole('link', { name: `Shared with ${owner}` })
		.click();
	const viewersPanel = viewer.page.getByRole('region', {
		name: `Shared with ${owner}`,
		exact: true
	});
	await expect(
		viewer.page.getByRole('list', { name: 'Accounts in this tab' }).getByRole('link')
	).toHaveText(['Joint checking']);
	await expect(viewersPanel.getByRole('heading', { name: 'Look-ahead' })).toBeVisible();
	await expect(viewersPanel.getByLabel('Line')).toBeVisible();
	await expect(viewersPanel.getByRole('button', { name: 'Link to the bill' })).toHaveCount(0);
	await expect(viewersPanel.getByRole('button', { name: 'Link as a transfer' })).toHaveCount(0);
	await expect(
		(await menuItem(viewer.page, 'Panel settings')).getByRole('button', { name: 'Edit' })
	).toHaveCount(0);
});

test('adding a yearly expected bill moves the lowest point', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day lowest');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(today)]);
	const checking = await manualAccount(
		page.request,
		'Lowest checking',
		'checking',
		100000,
		addDays(today, -10)
	);

	await page.goto('/finance-day');
	const mine = page.getByRole('region', { name: 'Personal', exact: true });
	const step = mine.getByRole('region', { name: 'Look-ahead' });
	const lowest = mine
		.getByRole('list', { name: 'Key figures' })
		.getByRole('listitem')
		.filter({ hasText: 'Lowest point' });
	await expect(lowest.getByText('$1,000.00', { exact: true })).toBeVisible();
	await expect(lowest.getByText(shownDay(today), { exact: true })).toBeVisible();
	await expect(step.getByLabel('Line').locator('option')).toHaveText([
		'All accounts',
		'Lowest checking'
	]);

	const due = addDays(today, 30);
	await ok(
		await page.request.post(`/api/v1/accounts/${checking.id}/expected`, {
			headers: origin,
			data: { postedOn: due, amountCents: -120000, description: 'Car insurance', repeat: 'yearly' }
		})
	);
	await page.reload();
	await expect(lowest.getByText('-$200.00', { exact: true })).toBeVisible();
	await expect(lowest.getByText(`${shownDay(due)}: Car insurance`, { exact: true })).toBeVisible();
	await expect(lowest.getByText('Expected', { exact: true })).toBeVisible();

	// The finance day after the bill opens to it.
	await step.getByRole('button', { name: 'Balance at each finance day', exact: true }).click();
	const points = page.getByRole('dialog', { name: 'Balance at each finance day' });
	const withBill = points.getByRole('row').filter({ hasText: '-$200' }).first();
	await withBill.getByRole('button', { name: /^Details for / }).click();
	await expect(points.getByText('Car insurance')).toBeVisible();
});

test('an overdue bill is on the finance day and opens from its alert', async ({ page }, info) => {
	await signInNew(page, info, 'Overdue bill');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(today)]);
	const due = addDays(today, -3);
	const checking = await manualAccount(
		page.request,
		'Bill checking',
		'checking',
		100000,
		addDays(today, -10)
	);
	await ok(
		await page.request.post(`/api/v1/accounts/${checking.id}/expected`, {
			headers: origin,
			data: { postedOn: due, amountCents: -6500, description: 'Phone', repeat: 'none' }
		})
	);

	await page.goto('/finance-day');
	const mine = page.getByRole('region', { name: 'Personal', exact: true });
	const row = mine.getByRole('row').filter({ has: page.getByRole('link', { name: 'Phone' }) });
	await expect(row).toHaveCount(1);
	await expect(row).toContainText('Overdue');
	await expect(row).toContainText('$65');

	await page.goto('/overview');
	const alert = page
		.getByRole('region', { name: 'Alerts' })
		.locator('.prompt')
		.filter({ hasText: 'Phone is overdue' });
	await expect(alert).toHaveCount(1);
	await expect(alert).toContainText(`Due ${shownDay(due)}`);
	await expect(alert).toContainText('$65 left to pay');
	await alert.getByRole('link', { name: 'Review' }).click();
	// The bill opens with the due date the alert is about.
	await expect(page).toHaveURL(/\/bills\/\d+\?due=/);
	await expect(page.getByRole('heading', { name: 'Phone', level: 1 })).toBeVisible();
	await expect(page.getByRole('button', { name: `Details for ${longDay(due)}` })).toHaveAttribute(
		'aria-expanded',
		'true'
	);
});

/** The same day a year later; Feb 29 becomes Feb 28. */
function nextYear(d: string): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	const dd = m === 2 && day === 29 ? 28 : day;
	return `${y + 1}-${String(m).padStart(2, '0')}-${String(dd).padStart(2, '0')}`;
}

test('a yearly expected deposit repeats after it is marked paid another way', async ({
	page
}, info) => {
	const who = await signInNew(page, info, 'Expected repeat');
	const { today } = await me(page.request);
	const checking = await manualAccount(
		page.request,
		'Repeat checking',
		'checking',
		100000,
		addDays(today, -10)
	);

	await page.goto(`/accounts/${checking.id}`);
	// On a manual account, a repeating one dated today goes in as expected.
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const add = page.getByRole('region', { name: 'Add a transaction' });
	await add.getByLabel('Description').fill('Bonus');
	await add.getByLabel('Amount').fill('1200');
	await add.getByLabel('Direction').selectOption('in');
	await add.getByLabel('Date').fill(today);
	await add.getByLabel('Repeat').selectOption('yearly');
	await add.getByRole('button', { name: 'Add transaction' }).click();

	const list = page.getByRole('region', { name: 'Transactions' });
	const row = transactionRow(list, 'Bonus');
	const date = row.getByRole('cell').first();
	await expect(date).toContainText(shownDay(today));
	// How often it repeats shows when the row opens.
	const opened = await openRow(list, 'Bonus');
	await expect(opened.getByText('Every year', { exact: true })).toBeVisible();

	// The tip of Paid another way says when to use it.
	const tip = page.getByRole('tooltip');
	if (info.project.name.startsWith('desktop')) {
		await opened.getByRole('button', { name: 'Paid another way', exact: true }).hover();
	} else {
		await opened.getByRole('button', { name: 'About Paid another way' }).click();
	}
	await expect(tip).toHaveText(
		'Use this when you paid it without a charge myFi can link: cash, or an account myFi does not track. A repeating one moves to its next date. A one-off one is removed.'
	);
	if (info.project.name.startsWith('desktop')) await page.mouse.move(0, 0);
	else await page.keyboard.press('Escape');
	await expect(tip).toBeHidden();

	// Paid another way on today's row moves it to the same day next year at
	// once, and history says so.
	await rowAction(list, 'Bonus', 'Paid another way');
	await expect(date).toContainText(shownDay(nextYear(today)));
	await expect(opened.getByText('Every year', { exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account History', exact: true }).click();
	const history = page.getByRole('region', { name: 'Account History' });
	const paid = history.getByRole('listitem').first();
	await expect(paid).toContainText(/Paid\s+Bonus\s+Expected transaction, paid another way/);
	await expect(paid).toContainText(`Next date ${shownDay(nextYear(today))}`);
	await expect(paid).toContainText(who);

	await page.keyboard.press('Escape');

	// Next year's row has not happened yet, so it asks first. Cancel keeps it.
	await rowAction(list, 'Bonus', 'Paid another way');
	const ask = page.getByRole('dialog', { name: 'Paid another way?' });
	await expect(ask).toContainText(
		`Bonus, $1,200 on ${shownDay(nextYear(today))}, has not happened yet. It moves to its next date. This cannot be undone.`
	);
	await ask.getByRole('button', { name: 'Cancel' }).click();
	await expect(ask).toBeHidden();
	await expect(date).toContainText(shownDay(nextYear(today)));

	// Edit changes the repeat.
	await rowAction(list, 'Bonus', 'Edit');
	const editing = rowBelow(row);
	await expect(editing.getByLabel('Repeat')).toHaveValue('yearly');
	await editing.getByLabel('Repeat').selectOption('monthly');
	await editing.getByRole('button', { name: 'Save' }).click();
	await expect(date).toContainText(shownDay(nextYear(today)));
	await expect(opened.getByText('Every month', { exact: true })).toBeVisible();
});

test('paid-from appears on card details', async ({ page }, info) => {
	await signInNew(page, info, 'Paid from');
	const { today } = await me(page.request);
	await manualAccount(page.request, 'Bills checking', 'checking', 100000, addDays(today, -10));
	const card = await manualAccount(page.request, 'Store card', 'card', -30000, addDays(today, -10));

	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Details', exact: true }).click();
	const details = page.getByRole('dialog', { name: 'Details' }).getByRole('region', {
		name: 'Details'
	});
	await details.getByRole('button', { name: 'Edit details' }).click();
	await details.getByLabel('Due day').fill('20');
	await details.getByLabel('Interest rate').fill('24.99');
	await details.getByLabel('Minimum payment').fill('25');
	// Only checking and savings accounts you can edit pay a card.
	await expect(details.getByLabel('Paid from').locator('option')).toHaveText([
		'None',
		'Bills checking'
	]);
	await details.getByLabel('Paid from').selectOption({ label: 'Bills checking' });
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details.getByRole('definition').filter({ hasText: 'Bills checking' })).toBeVisible();

	// Choosing None clears it.
	await details.getByRole('button', { name: 'Edit details' }).click();
	await expect(details.getByLabel('Paid from')).toHaveValue(/\d+/);
	await details.getByLabel('Paid from').selectOption({ label: 'None' });
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details.getByText('20th of each month', { exact: true })).toBeVisible();
	await expect(details.getByRole('definition').filter({ hasText: 'Not set' })).toBeVisible();
});

test('the payer picks the account a recurring bill is paid from', async ({ page }, info) => {
	await signInNew(page, info, 'Recurring paid from');
	const { person, today } = await me(page.request);
	await manualAccount(page.request, 'Rent checking', 'checking', 100000, addDays(today, -10));
	const group = await ok<{ id: number }>(
		await page.request.post('/api/v1/groups', {
			headers: origin,
			data: { name: `Paid from ${info.project.name} ${info.retry}` }
		})
	);
	const type = await ok<{ id: number }>(
		await page.request.post(`/api/v1/groups/${group.id}/bill-types`, {
			headers: origin,
			data: { name: 'Home', portions: [{ personId: person.id, bp: 10000 }] }
		})
	);
	await ok(
		await page.request.post(`/api/v1/groups/${group.id}/recurring-bills`, {
			headers: origin,
			data: {
				billTypeId: type.id,
				payee: 'Landlord',
				payerId: person.id,
				expectedCents: 90000,
				dayOfMonth: 1,
				startMonth: today.slice(0, 7)
			}
		})
	);

	await page.goto(`/groups/${group.id}/settings`);
	const bill = page
		.getByRole('region', { name: 'Recurring bills' })
		.getByRole('listitem')
		.filter({ hasText: 'Landlord' });
	const from = bill.getByLabel('Paid from');
	await expect(from).toHaveValue('');
	await from.selectOption({ label: 'Rent checking' });
	await bill.getByRole('button', { name: 'Save Landlord paid from', exact: true }).click();
	await expect(bill.getByText('Saved.', { exact: true })).toBeVisible();

	await page.reload();
	await expect(bill.getByLabel('Paid from')).not.toHaveValue('');
	await expect(bill.getByLabel('Paid from').locator('option:checked')).toHaveText('Rent checking');
});

test('a panel shows its history, and Profile does not', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day history');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(today)]);
	await manualAccount(page.request, 'History checking', 'checking', 100000, addDays(today, -40));

	await page.goto('/finance-day');
	const openMenu = async (item: string) => {
		await page.getByRole('button', { name: 'Panel menu' }).click();
		await page
			.getByRole('dialog', { name: 'Panel menu' })
			.getByRole('button', { name: item, exact: true })
			.click();
		return page.getByRole('dialog', { name: item });
	};
	const settings = await openMenu('Panel settings');
	await settings.getByRole('button', { name: 'Edit' }).click();
	await settings.getByLabel('Spending Budget per period').fill('650');
	await settings.getByLabel('Default paying account').selectOption({ label: 'History checking' });
	await settings.getByRole('button', { name: 'Save' }).click();
	await expect(settings.getByText('$650 per period')).toBeVisible();

	await page.keyboard.press('Escape');
	const history = await openMenu('History');
	await expect(changeLine(history, 'Changed Spending Budget')).toContainText('$650');
	await expect(changeLine(history, 'Changed Default paying account')).toContainText(
		'History checking'
	);
	await expect(history.getByText('Finance days')).toHaveCount(0);

	await page.goto('/profile');
	const changes = page.getByRole('region', { name: 'Changes' });
	await expect(changeLine(changes, 'Changed Finance days')).toBeVisible();
	await expect(changes.getByText('Spending Budget')).toHaveCount(0);
	await expect(changes.getByText('Default paying account')).toHaveCount(0);
});

test('late pay asks for its deposit, and a linked one moves into In', async ({ page }, info) => {
	await signInNew(page, info, 'Late pay');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(addDays(today, -5))]);
	const account = await manualAccount(
		page.request,
		'Pay checking',
		'checking',
		100000,
		addDays(today, -20)
	);
	const addPay = async (name: string, amountCents: number, on: string) =>
		ok(
			await page.request.post(`/api/v1/accounts/${account.id}/pay-sources`, {
				headers: origin,
				data: {
					name,
					amountCents,
					schedule: 'weekly',
					startOn: on,
					stoppedOn: addDays(on, 1),
					closedDay: 'keep'
				}
			})
		);
	await addPay('Salary', 250000, addDays(today, -2));
	await addPay('Tips', 4000, addDays(today, -1));

	// Two days late, it still counts on the upcoming finance day.
	const panel = page.getByRole('region', { name: 'Personal', exact: true });
	await page.goto('/finance-day');
	await expect(
		panel.getByText(`Salary of ${shownDay(addDays(today, -2))} has not arrived`)
	).toBeVisible();
	await expect(panel.getByRole('button', { name: 'Choose the deposit' })).toHaveCount(0);
	const next = page.getByRole('navigation', { name: 'Finance days' }).getByRole('link').last();
	await next.click();
	const inRow = panel
		.getByRole('row')
		.filter({ has: page.getByRole('button', { name: 'In', exact: true }) });
	await expect(inRow).toContainText('$2,540');
	await expect(inRow).toContainText('$2,540 still expected');

	// A typed deposit is offered. Linked, it is money in, and nothing is
	// counted twice.
	await ok(
		await page.request.post(`/api/v1/accounts/${account.id}/entries`, {
			headers: origin,
			data: { postedOn: today, amountCents: 240000, description: 'Paycheck' }
		})
	);
	await page.goto('/finance-day');
	await panel.getByRole('button', { name: 'Choose the deposit' }).first().click();
	const choose = page.getByRole('dialog', { name: 'Choose the deposit' });
	await choose.getByRole('button', { name: `Link Paycheck, ${shownDay(today)}` }).click();
	await expect(panel.getByText('Salary of', { exact: false })).toHaveCount(0);

	// The other one is not coming.
	await panel.getByRole('button', { name: 'Not coming' }).click();
	await page
		.getByRole('dialog', { name: 'Tips is not coming?' })
		.getByRole('button', { name: 'Not coming' })
		.click();
	await expect(panel.getByText('has not arrived')).toHaveCount(0);
	await next.click();
	await expect(inRow).toContainText('$2,400');
	await expect(inRow).not.toContainText('still expected');

	// On the account the deposit goes by its pay, with a Pay tag.
	await page.goto(`/accounts/${account.id}`);
	await expect(
		transactionRow(page.locator('main'), 'Salary').getByText('Pay', { exact: true })
	).toBeVisible();
});

test('the finance day explains its figures', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day help');
	const { today } = await me(page.request);
	await setFinanceDays(page.request, [dayOf(today)]);
	await manualAccount(page.request, 'Help checking', 'checking', 100000, addDays(today, -10));

	await page.goto('/finance-day');
	for (const [name, words] of [
		['After this finance day', 'what is left of your Spending Budget'],
		['Lowest point', 'next 12 months'],
		['Look-ahead', 'Pay is added on its date']
	] as const) {
		const about = page.getByRole('button', { name: `About ${name}`, exact: true });
		await about.click();
		await expect(page.getByRole('tooltip').filter({ hasText: words })).toBeVisible();
		await page.keyboard.press('Escape');
		await expect(page.getByRole('tooltip')).toHaveCount(0);
	}

	// A button shows its own tip on hover or keyboard focus, and has a "?"
	// only on a touch screen.
	const balances = page.getByRole('button', { name: 'Balance at each finance day', exact: true });
	const about = page.getByRole('button', { name: 'About Balance at each finance day' });
	const tip = page.getByRole('tooltip').filter({ hasText: 'Open a day' });
	await expect(balances).toHaveAccessibleDescription(/Open a day/);
	if (info.project.name.startsWith('desktop')) {
		await expect(about).toBeHidden();
		await balances.hover();
		await expect(tip).toBeVisible();
		await page.mouse.move(0, 0);
		await expect(tip).toBeHidden();
		await page.getByRole('button', { name: 'About Look-ahead' }).focus();
		await page.keyboard.press('Tab');
		await expect(balances).toBeFocused();
		await expect(tip).toBeVisible();
		await page.keyboard.press('Escape');
		await expect(tip).toBeHidden();
		// A click opens the popup, without the tip over it.
		await balances.click();
		await expect(page.getByRole('dialog', { name: 'Balance at each finance day' })).toBeVisible();
		await expect(tip).toBeHidden();
	} else {
		await about.click();
		await expect(tip).toBeVisible();
	}

	await page.goto('/overview');
	for (const name of [
		'Allocated on finance day',
		'Balance after allocation',
		'Critical Debt',
		'Long Term Debt'
	]) {
		await expect(page.getByRole('button', { name: `About ${name}`, exact: true })).toBeVisible();
	}
});

test('a card paid every finance day is on this finance day', async ({ page }, info) => {
	await signInNew(page, info, 'Card every finance day');
	const { today } = await me(page.request);
	// Finance days today and 14 days on; the card is due after the second.
	await setFinanceDays(page.request, [dayOf(today), dayOf(addDays(today, 14))]);
	const checking = await manualAccount(
		page.request,
		'Pay checking',
		'checking',
		100000,
		addDays(today, -10)
	);
	const card = await manualAccount(
		page.request,
		'Everyday card',
		'card',
		-25000,
		addDays(today, -10)
	);
	await done(
		await page.request.put(`/api/v1/accounts/${card.id}/details`, {
			headers: origin,
			data: {
				dueDay: dayOf(addDays(today, 20)),
				rateBp: 1999,
				minPaymentCents: 2500,
				paidFromAccountId: checking.id
			}
		})
	);
	await page.goto('/finance-day');
	const toPay = page
		.getByRole('region', { name: 'Personal', exact: true })
		.getByRole('region', { name: 'Pay before the next finance day' });
	await expect(toPay).toBeVisible();
	await expect(toPay.getByText('Everyday card')).toHaveCount(0);

	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Details', exact: true }).click();
	const details = page.getByRole('region', { name: 'Details' });
	await details.getByRole('button', { name: 'Edit details' }).click();
	await details.getByLabel('How you pay it').selectOption({ label: 'In full every finance day' });
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details.getByText('In full every finance day', { exact: true })).toBeVisible();

	await page.goto('/finance-day');
	const row = toPay.getByRole('row').filter({ hasText: 'Everyday card' });
	await expect(row).toHaveCount(1);
	await expect(row.getByText('$250', { exact: true })).toBeVisible();
	await expect(row.getByText(`Finance day ${shownDay(today)}`)).toBeVisible();
});
