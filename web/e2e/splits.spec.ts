import type { APIRequestContext, Browser, Page, TestInfo } from '@playwright/test';
import { themes } from '../src/lib/tokens';
import { appURL } from './constants';
import { expect, test } from './fixtures';
import { signIn } from './helpers';

// Every test makes its own group through the API, signed in as Jordan, with
// Casey as the second member. The four projects share one database and run in
// parallel, so group names carry the project and test names.

type Seed = {
	groupId: number;
	jordanId: number;
	caseyId: number;
	billTypeId: number;
	today: string;
	casey: APIRequestContext;
};

// Unsafe requests with a session cookie need the Origin a browser would send.
const origin = { Origin: appURL };

async function ok<T>(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<T> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
	return (await res.json()) as T;
}

/** The month before "YYYY-MM-DD", as "YYYY-MM". */
function monthBefore(date: string): string {
	const y = parseInt(date.slice(0, 4), 10);
	const m = parseInt(date.slice(5, 7), 10);
	return m === 1 ? `${y - 1}-12` : `${y}-${String(m - 1).padStart(2, '0')}`;
}

function monthName(month: string): string {
	return new Date(`${month}-15T00:00:00Z`).toLocaleString('en-US', {
		month: 'long',
		timeZone: 'UTC'
	});
}

/**
 * Signs Jordan in on page and Casey in on a second browser context, then makes
 * a group of the two with one 50/50 bill type.
 */
async function seedGroup(
	page: Page,
	browser: Browser,
	info: TestInfo,
	name: string
): Promise<Seed> {
	const caseyContext = await browser.newContext();
	const caseyPage = await caseyContext.newPage();
	await signIn(caseyPage, 'Casey');
	const casey = caseyPage.request;
	const caseyMe = await ok<{ person: { id: number } }>(await casey.get('/api/v1/me'));

	await signIn(page, 'Jordan', '/profile');
	const jordan = page.request;
	const me = await ok<{ person: { id: number }; today: string }>(await jordan.get('/api/v1/me'));

	const group = await ok<{ id: number }>(
		await jordan.post('/api/v1/groups', {
			headers: origin,
			data: { name: `${name} ${info.project.name}` }
		})
	);
	await ok(
		await jordan.post(`/api/v1/groups/${group.id}/members`, {
			headers: origin,
			data: { personId: caseyMe.person.id }
		})
	);
	const billType = await ok<{ id: number }>(
		await jordan.post(`/api/v1/groups/${group.id}/bill-types`, {
			headers: origin,
			data: {
				name: 'Household',
				portions: [
					{ personId: me.person.id, bp: 5000 },
					{ personId: caseyMe.person.id, bp: 5000 }
				]
			}
		})
	);
	return {
		groupId: group.id,
		jordanId: me.person.id,
		caseyId: caseyMe.person.id,
		billTypeId: billType.id,
		today: me.today,
		casey
	};
}

async function addBill(
	request: APIRequestContext,
	s: Seed,
	payee: string,
	payerId: number,
	cents: number,
	date: string
) {
	return ok<{ id: number }>(
		await request.post(`/api/v1/groups/${s.groupId}/bills`, {
			headers: origin,
			data: { billTypeId: s.billTypeId, payee, payerId, date, actualCents: cents }
		})
	);
}

async function addRecurring(
	request: APIRequestContext,
	s: Seed,
	payee: string,
	payerId: number,
	expectedCents: number,
	startMonth: string
) {
	return ok<{ id: number }>(
		await request.post(`/api/v1/groups/${s.groupId}/recurring-bills`, {
			headers: origin,
			data: { billTypeId: s.billTypeId, payee, payerId, expectedCents, dayOfMonth: 1, startMonth }
		})
	);
}

type Bill = { id: number; payee: string; date: string; recurringBillId?: number };

/**
 * The design's worked example in this month: Jordan pays the 5,000 mortgage
 * and a 212 electric bill (expected 180, from a recurring bill); Casey pays a
 * 10,000 contractor; all 50/50.
 */
async function seedSpecExample(
	page: Page,
	browser: Browser,
	info: TestInfo,
	name: string
): Promise<Seed> {
	const s = await seedGroup(page, browser, info, name);
	const jordan = page.request;
	const month = s.today.slice(0, 7);
	const recurring = await addRecurring(jordan, s, 'Electric', s.jordanId, 18000, month);
	const view = await ok<{ bills: Bill[] }>(
		await jordan.get(`/api/v1/groups/${s.groupId}/months/${month}`)
	);
	const electric = view.bills.find((b) => b.recurringBillId === recurring.id);
	expect(electric, 'the recurring bill made this month').toBeDefined();
	await ok(
		await jordan.put(`/api/v1/groups/${s.groupId}/bills/${electric!.id}`, {
			headers: origin,
			data: {
				billTypeId: s.billTypeId,
				payee: 'Electric',
				payerId: s.jordanId,
				date: electric!.date,
				actualCents: 21200,
				comment: 'Rate went up this month'
			}
		})
	);
	await addBill(jordan, s, 'Mortgage', s.jordanId, 500000, s.today);
	await addBill(jordan, s, 'Contractor', s.caseyId, 1000000, s.today);
	return s;
}

test('shows the spec example settlement', async ({ page, browser }, info) => {
	const s = await seedSpecExample(page, browser, info, 'Example');
	const month = s.today.slice(0, 7);
	await page.goto(`/splits?group=${s.groupId}`);

	await expect(page).toHaveURL(new RegExp(`/splits\\?group=${s.groupId}&month=${month}$`));
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
	await expect(page.getByText('Jordan pays Casey $2,394')).toBeVisible();
	await expect(page.getByText('$5,212 / $7,606')).toBeVisible();
	await expect(page.getByText('$10,000 / $7,606')).toBeVisible();
	await expect(
		page.getByRole('button', { name: `Mark ${monthName(month)} settled` })
	).toBeEnabled();
	for (const payee of ['Mortgage', 'Electric', 'Contractor']) {
		await expect(page.getByRole('link', { name: payee }).filter({ visible: true })).toHaveCount(1);
	}
	await expect(
		page.getByRole('link', { name: 'Mortgage' }).filter({ visible: true })
	).toHaveAttribute('href', /^\/bills\/\d+$/);

	if (!info.project.name.startsWith('phone')) {
		await expect(
			page
				.getByRole('navigation', { name: 'Main' })
				.getByRole('link', { name: `Example ${info.project.name}` })
		).toHaveAttribute('aria-current', 'true');
	}
});

test('difference and comment shown in attention color', async ({ page, browser }, info) => {
	const s = await seedSpecExample(page, browser, info, 'Colors');
	await page.goto(`/splits?group=${s.groupId}`);

	const theme = info.project.name.endsWith('dark') ? themes.dark : themes.light;
	const n = parseInt(theme.attention.slice(1), 16);
	const attention = `rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`;

	const diff = page.getByText('+$32', { exact: true }).filter({ visible: true });
	await expect(diff).toHaveCount(1);
	await expect(diff).toHaveCSS('color', attention);
	const comment = page.getByText('Rate went up this month').filter({ visible: true });
	await expect(comment).toHaveCount(1);
	await expect(comment).toHaveCSS('border-left-color', attention);
	await expect(page.getByText('$180', { exact: false }).filter({ visible: true })).toHaveCount(1);
});

test('settle moves overdue bills and locks the month', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Settle');
	const jordan = page.request;
	const thisMonth = s.today.slice(0, 7);
	const last = monthBefore(s.today);
	// A bill and a recurring bill in last month: last month's expected bill is
	// dated the 1st of last month, so it is overdue on every day.
	await addBill(jordan, s, 'Groceries', s.jordanId, 10000, `${last}-15`);
	await addRecurring(jordan, s, 'Water', s.caseyId, 4000, last);

	await page.goto(`/splits?group=${s.groupId}`);
	await expect(page).toHaveURL(new RegExp(`month=${last}$`));
	await expect(page.getByText('Overdue').filter({ visible: true })).toHaveCount(1);

	const open = page.getByRole('button', { name: `Mark ${monthName(last)} settled` });
	await open.click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();
	await expect(dialog.getByText(`These move to ${monthName(thisMonth)}`)).toBeVisible();
	await expect(dialog.getByText('Water')).toBeVisible();
	await expect(dialog.getByText('Casey pays Jordan $50')).toBeVisible();

	// Escape closes it and focus goes back to the button.
	await page.keyboard.press('Escape');
	await expect(dialog).toBeHidden();
	await expect(open).toBeFocused();

	await open.click();
	await dialog.getByRole('button', { name: 'Settle' }).click();
	await expect(page.getByText(`${monthName(last)} is settled`)).toBeVisible();
	await expect(page.getByText('Casey paid Jordan $50')).toBeVisible();
	await expect(page.getByRole('button', { name: `Mark ${monthName(last)} settled` })).toHaveCount(
		0
	);
	await expect(page.getByRole('link', { name: 'Add bill' })).toHaveCount(0);
	await expect(page.getByText('Water')).toHaveCount(0);

	// The month picker opens this month, which now holds both Water bills.
	await page.getByRole('button', { name: /Choose a month/ }).click();
	await page
		.getByRole('button', { name: `${monthName(thisMonth)} ${thisMonth.slice(0, 4)}` })
		.click();
	await expect(page).toHaveURL(new RegExp(`month=${thisMonth}$`));
	await expect(page.getByRole('link', { name: 'Water' }).filter({ visible: true })).toHaveCount(2);
});

test('stale settle shows the changed message', async ({ page, browser }, info) => {
	const s = await seedSpecExample(page, browser, info, 'Stale');
	const month = s.today.slice(0, 7);
	await page.goto(`/splits?group=${s.groupId}`);
	await expect(page.getByText('Jordan pays Casey $2,394')).toBeVisible();

	await addBill(s.casey, s, 'Paint', s.caseyId, 2000, s.today);

	await page.getByRole('button', { name: `Mark ${monthName(month)} settled` }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Settle' }).click();
	await expect(page.getByText('Something changed. Check the new amounts.')).toBeVisible();
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(page.getByText('Jordan pays Casey $2,404')).toBeVisible();
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
});

test('skeleton shows while loading', async ({ page, browser }, info) => {
	const s = await seedSpecExample(page, browser, info, 'Skeleton');
	let release: () => void = () => {};
	const held = new Promise<void>((r) => (release = r));
	await page.route(/\/api\/v1\/groups\/\d+\/months\/\d{4}-\d{2}$/, async (route) => {
		await held;
		await route.continue();
	});
	await page.goto(`/splits?group=${s.groupId}`);
	await expect(page.getByRole('status', { name: 'Loading' })).toBeVisible();
	await expect(page.getByText('Jordan pays Casey $2,394')).toHaveCount(0);
	release();
	await expect(page.getByText('Jordan pays Casey $2,394')).toBeVisible();
	await expect(page.getByRole('status', { name: 'Loading' })).toHaveCount(0);
});

test('an unknown group falls back to the first group with a notice', async ({ page }) => {
	await signIn(page, 'Jordan', '/profile');
	await ok(
		await page.request.post('/api/v1/groups', {
			headers: origin,
			data: { name: `Fallback ${test.info().project.name}` }
		})
	);
	await page.goto('/splits?group=999999999');
	await expect(page).toHaveURL(/\/splits\?group=\d+&month=\d{4}-\d{2}$/);
	expect(new URL(page.url()).searchParams.get('group')).not.toBe('999999999');
	await expect(page.getByText(/^That group is not available\. This shows .+\.$/)).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Splits' })).toBeVisible();
});

test('groups that fail to load offer Try again', async ({ page }) => {
	await signIn(page, 'Jordan', '/profile');
	await page.route('**/api/v1/groups', (route) =>
		route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"title":"x"}' })
	);
	await page.goto('/splits');
	const main = page.getByRole('main');
	await expect(main.getByText('Groups could not be loaded.')).toBeVisible();
	await expect(main.getByText('Create a group to start splitting bills')).toHaveCount(0);

	await page.unroute('**/api/v1/groups');
	await main.getByRole('button', { name: 'Try again' }).click();
	await expect(main.getByText('Groups could not be loaded.')).toHaveCount(0);
	await expect(page).toHaveURL(/\/splits\?group=\d+&month=\d{4}-\d{2}$/);
});
