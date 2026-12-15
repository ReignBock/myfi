import type { APIRequestContext, BrowserContext, Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as people of its own, named for the test and the
// project, so finance days, accounts and panels never meet another
// project's. Accounts are manual, made through the API.

const opened: BrowserContext[] = [];
test.afterEach(async () => {
	await Promise.all(opened.splice(0).map((c) => c.close()));
});

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** "2026-12-04" as the page shows it: "Dec 4". */
function shortDay(d: string): string {
	const [, m, day] = d.split('-').map(Number) as [number, number, number];
	return `${months[m - 1]} ${day}`;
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
	await expect(page.getByRole('region', { name: 'Mine' })).toHaveCount(0);

	await setFinanceDays(page.request, [dayOf(today)]);
	await manualAccount(page.request, 'Steps checking', 'checking', 100000, addDays(today, -40));

	// The overview's heading opens the current finance day.
	await page.goto('/overview');
	await page.getByRole('link', { name: 'Due by finance day' }).click();
	await expect(page).toHaveURL(/\/finance-day$/);
	await expect(
		page.getByRole('heading', { level: 1, name: `Finance day, ${shortDay(today)}` })
	).toBeVisible();

	const mine = page.getByRole('region', { name: 'Mine', exact: true });
	await expect(mine.getByText('Steps checking').first()).toBeVisible();
	await expect(mine.getByRole('heading', { level: 3 })).toHaveText([
		'1. Confirm balances',
		'2. Since the last finance day',
		'3. Pay before the next finance day',
		'4. Look-ahead',
		'Panel settings'
	]);
	const review = mine.getByRole('region', { name: '2. Since the last finance day' });
	await expect(
		review.getByText(`${shortDay(addDays(today, -1))}`, { exact: false }).first()
	).toBeVisible();
	await expect(
		mine
			.getByRole('region', { name: '4. Look-ahead' })
			.getByText(`$1,000 on ${shortDay(today)}`, { exact: true })
	).toBeVisible();

	// An earlier finance day is read-only and has no look-ahead.
	await page
		.getByRole('navigation', { name: 'Finance days' })
		.getByRole('link', { name: 'Earlier' })
		.click();
	await expect(page.getByText('The look-ahead is on the current finance day.')).toBeVisible();
	await expect(mine.getByRole('button', { name: 'Edit' })).toHaveCount(0);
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

	await page.goto('/finance-day');
	const step = page
		.getByRole('region', { name: 'Mine', exact: true })
		.getByRole('region', { name: '1. Confirm balances' });
	const rows = step.getByRole('listitem');
	await expect(rows).toHaveCount(before.length);
	await expect(rows.first().getByText('Confirm loan')).toBeVisible();
	await expect(rows.first().getByText('Predicted', { exact: true })).toBeVisible();

	await rows.first().getByRole('button', { name: 'Confirm' }).click();
	await expect(rows).toHaveCount(before.length - 1);
	const after = await predictions();
	expect(after[0]!.lastConfirmedOn).toBe(before[0]!.onDay);
	expect(after[0]!.lastConfirmedCents).toBe(before[0]!.balanceCents);
});

test('setting a spending amount shows spending against it', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day spending');
	const { today } = await me(page.request);
	// The last finance day was 20 days ago, so a spending amount set now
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
	const mine = page.getByRole('region', { name: 'Mine', exact: true });
	const settings = mine.getByRole('region', { name: 'Panel settings' });
	await expect(settings.getByText('Not set')).toBeVisible();
	await settings.getByRole('button', { name: 'Edit' }).click();
	await settings.getByLabel('Spending amount per period').fill('700');
	await settings.getByLabel('Default paying account').selectOption({ label: 'Spending checking' });
	await settings.getByRole('button', { name: 'Save' }).click();
	await expect(settings.getByText('$700 per period')).toBeVisible();
	await expect(settings.getByText('Spending checking')).toBeVisible();

	// A second finance day today closes the period that started 20 days ago:
	// today's finance day reviews it against the amount set for it.
	await setFinanceDays(page.request, [dayOf(earlier), dayOf(today)]);
	await page.reload();
	const review = mine.getByRole('region', { name: '2. Since the last finance day' });
	await expect(review.getByText('Spending $45 of $700')).toBeVisible();
	await review.getByText('Spending $45 of $700').click();
	await expect(review.locator('details[open]').getByText('Groceries')).toBeVisible();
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

	// The owner can change the shared panel.
	await page.goto('/finance-day');
	const ownersPanel = page.getByRole('region', { name: `Shared with ${viewer.name}`, exact: true });
	await expect(ownersPanel.getByText('Joint checking').first()).toBeVisible();
	await expect(ownersPanel.getByRole('button', { name: 'Edit' })).toBeVisible();
	await expect(ownersPanel.getByRole('button', { name: 'Add pay' })).toBeVisible();

	// The viewer sees it, with no way to change it.
	await viewer.page.goto('/finance-day');
	const viewersPanel = viewer.page.getByRole('region', {
		name: `Shared with ${owner}`,
		exact: true
	});
	await expect(viewersPanel.getByText('Joint checking').first()).toBeVisible();
	await expect(viewersPanel.getByRole('heading', { name: '4. Look-ahead' })).toBeVisible();
	await expect(viewersPanel.getByLabel('Line')).toBeVisible();
	await expect(viewersPanel.getByRole('button', { name: 'Edit' })).toHaveCount(0);
	await expect(viewersPanel.getByRole('button', { name: 'Add pay' })).toHaveCount(0);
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
	const step = page
		.getByRole('region', { name: 'Mine', exact: true })
		.getByRole('region', { name: '4. Look-ahead' });
	await expect(step.getByText(`$1,000 on ${shortDay(today)}`, { exact: true })).toBeVisible();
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
	const lowest = step.getByText(`-$200 on ${shortDay(due)}: Car insurance`, { exact: true });
	await expect(lowest).toBeVisible();
	await expect(step.locator('.lowest').getByText('Expected', { exact: true })).toBeVisible();

	// The finance day after the bill opens to it.
	await step.getByText('Balance at each finance day', { exact: true }).click();
	const points = step.getByRole('list', { name: 'Balance at each finance day' });
	const withBill = points.getByRole('listitem').filter({ hasText: '-$200' }).first();
	await withBill.locator('summary').click();
	await expect(withBill.getByText('Car insurance')).toBeVisible();
});
