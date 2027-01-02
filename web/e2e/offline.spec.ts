import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { openControlled, openRow, signIn, signInNew } from './helpers';
import { addBill, closeSeeds, monthName, ok, origin, seedGroup } from './seed';

test.afterEach(closeSeeds);

const banner =
	/^You're offline\. Showing what was saved at \d{1,2}:\d{2} (AM|PM)\. It may be out of date\.$/;

/** The text of every answer saved in the myfi-api cache, keyed by URL. */
async function savedAnswers(page: Page): Promise<Record<string, string>> {
	return page.evaluate(async () => {
		const out: Record<string, string> = {};
		if (!(await caches.has('myfi-api'))) return out;
		const cache = await caches.open('myfi-api');
		for (const req of await cache.keys()) {
			const res = await cache.match(req);
			out[req.url] = res ? await res.text() : '';
		}
		return out;
	});
}

/** Makes a group only Jordan is in, so Casey has no right to its data. */
async function jordanOnlyGroup(page: Page, name: string): Promise<{ id: number; name: string }> {
	await signIn(page, 'Jordan', '/profile');
	const group = await ok<{ id: number; name: string }>(
		await page.request.post('/api/v1/groups', {
			headers: origin,
			data: { name: `${name} ${test.info().project.name} ${Date.now()}` }
		})
	);
	return group;
}

test('shows saved splits offline with banner', async ({ page, context, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Offline');
	await addBill(page.request, s, 'Water', s.jordanId, 4800, s.today);
	const month = s.today.slice(0, 7);
	const url = `/splits?group=${s.groupId}&month=${month}`;

	await openControlled(page, url);
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
	await expect(page.getByRole('status').filter({ hasText: "You're offline" })).toHaveCount(0);

	await context.setOffline(true);
	await page.reload();
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
	await expect(page.getByRole('link', { name: 'Water' }).filter({ visible: true })).toHaveCount(1);
	await expect(page.getByRole('status').filter({ hasText: "You're offline" })).toHaveText(banner);

	await context.setOffline(false);
	// Back online, the saved data stays marked until the page loads afresh.
	await expect(page.getByRole('status').filter({ hasText: 'Showing what was saved' })).toHaveText(
		/^Showing what was saved at \d{1,2}:\d{2} (AM|PM)\. It may be out of date\.$/
	);
	await page.reload();
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
	await expect(page.getByText('Showing what was saved')).toHaveCount(0);
});

test('save is disabled offline', async ({ page, context, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Offline save');
	await addBill(page.request, s, 'Gas', s.jordanId, 3000, s.today);
	const month = s.today.slice(0, 7);

	const splits = `/splits?group=${s.groupId}&month=${month}`;
	await openControlled(page, splits);
	const settle = page.getByRole('button', { name: `Mark ${monthName(month)} settled` });
	await expect(settle).toBeEnabled();
	await page.goto(`/add?group=${s.groupId}`);
	const save = page.getByRole('button', { name: 'Save' });
	await expect(save).toBeEnabled();

	await context.setOffline(true);
	await expect(save).toBeDisabled();
	await expect(save).toHaveAccessibleDescription('Needs a connection');
	await expect(page.getByText('Needs a connection')).toBeVisible();

	// Marking a month settled needs a connection too.
	await page.goto(splits);
	await expect(settle).toBeDisabled();
	await expect(settle).toHaveAccessibleDescription('Needs a connection');

	await context.setOffline(false);
	await expect(settle).toBeEnabled();
});

test('sign out clears offline data', async ({ page, context }) => {
	const group = await jordanOnlyGroup(page, 'Private');
	const url = `/splits?group=${group.id}`;
	await openControlled(page, url);
	await expect(page.getByRole('heading', { name: new RegExp(group.name) })).toBeVisible();
	expect(JSON.stringify(await savedAnswers(page))).toContain(group.name);

	await page.goto('/profile');
	await page.getByRole('button', { name: 'Sign out' }).click();
	await page.waitForURL((u) => u.pathname === '/');
	expect(await savedAnswers(page)).toEqual({});

	await signIn(page, 'Casey');
	await context.setOffline(true);
	await page.goto(url);
	await expect(page.getByRole('main')).toBeVisible();
	await expect(page.getByText(group.name)).toHaveCount(0);
	expect(JSON.stringify(await savedAnswers(page))).not.toContain(group.name);

	await context.setOffline(false);
});

test('a worker that takes over an open page keeps what the page loads next', async ({
	page
}, info) => {
	// The page registers the worker when the test says so, after it read /me.
	await page.addInitScript(() => {
		const workers = navigator.serviceWorker;
		const register = workers.register.bind(workers);
		workers.register = (...args) =>
			new Promise((resolve) =>
				addEventListener('test:register', () => resolve(register(...args)), { once: true })
			);
	});
	const name = await signInNew(page, info, 'Takeover');
	const profile = page.getByRole('heading', { name, level: 1 });
	await expect(profile).toBeVisible();
	expect(await page.evaluate(() => navigator.serviceWorker.controller)).toBeNull();
	await page.evaluate(() => dispatchEvent(new Event('test:register')));
	const saved = async () =>
		Object.keys(await savedAnswers(page)).map((url) => new URL(url).pathname);
	await expect.poll(saved).toContain('/api/v1/me');

	// The next page load reads /me first, and what was saved stays.
	const other = '/api/v1/savings-coverage'; // Profile does not load it
	await page.evaluate((path) => fetch(path), other);
	await expect.poll(saved).toContain(other);
	await page.goto('/profile');
	await expect(profile).toBeVisible();
	expect(await saved()).toContain(other);
});

test('another person signing in clears offline data', async ({ page, context }) => {
	const group = await jordanOnlyGroup(page, 'Private switch');
	const url = `/splits?group=${group.id}`;
	await openControlled(page, url);
	await expect(page.getByRole('heading', { name: new RegExp(group.name) })).toBeVisible();
	expect(JSON.stringify(await savedAnswers(page))).toContain(group.name);

	// The session ends without signing out, and Casey signs in on the same device.
	await context.clearCookies();
	await signIn(page, 'Casey');
	await expect(page.getByRole('main')).toBeVisible();
	expect(JSON.stringify(await savedAnswers(page))).not.toContain(group.name);

	await context.setOffline(true);
	await page.goto(url);
	await expect(page.getByRole('main')).toBeVisible();
	await expect(page.getByText(group.name)).toHaveCount(0);

	await context.setOffline(false);
});

test('a sign-in starts empty even when the first /me fails', async ({ page, context }) => {
	const group = await jordanOnlyGroup(page, 'Private failed me');
	const url = `/splits?group=${group.id}`;
	await openControlled(page, url);
	await expect(page.getByRole('heading', { name: new RegExp(group.name) })).toBeVisible();
	expect(JSON.stringify(await savedAnswers(page))).toContain(group.name);

	// Jordan's session ends without signing out. Casey signs in, and her
	// first /me fails at the network, so the worker would fall back to a saved one.
	await context.clearCookies();
	await context.route('**/api/v1/me', (route) => route.abort(), { times: 1 });
	await page.goto('/auth/login');
	await page.getByRole('link', { name: 'Casey', exact: true }).click();
	await page.waitForURL((u) => u.pathname === '/');
	await expect(page.getByText('myFi is not reachable right now.')).toBeVisible();
	await expect(page.getByText(group.name)).toHaveCount(0);
	expect(JSON.stringify(await savedAnswers(page))).not.toContain(group.name);

	await page.goto(url);
	await expect(page.getByRole('main')).toBeVisible();
	await expect(page.getByText(group.name)).toHaveCount(0);
	expect(JSON.stringify(await savedAnswers(page))).not.toContain(group.name);
});

test('the landing page offline with nothing saved says myFi is unreachable', async ({
	page,
	context
}) => {
	await openControlled(page, '/');
	await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
	expect(await savedAnswers(page)).toEqual({});

	await context.setOffline(true);
	await page.reload();
	await expect(page.getByText('myFi is not reachable right now.')).toBeVisible();
	await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toHaveCount(0);

	await context.setOffline(false);
});

test('an open row offline disables what needs a connection', async ({ page, context }, info) => {
	await signInNew(page, info, 'Offline row menu');
	const account = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Offline checking',
				kind: 'checking',
				startingBalanceCents: 10000,
				startingOn: '2026-01-01'
			}
		})
	);
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	await ok(
		await page.request.post(`/api/v1/accounts/${account.id}/entries`, {
			headers: origin,
			data: { postedOn: today, amountCents: -1200, description: 'Corner shop' }
		})
	);
	await openControlled(page, `/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(list.locator('td.desc').getByText('Corner shop')).toBeVisible();

	await context.setOffline(true);
	await expect(page.getByRole('status').filter({ hasText: "You're offline" })).toBeVisible();
	// The actions that change the server share one note saying why they are
	// off. Edit stays on: only its Save needs the connection.
	const actions = (await openRow(list, 'Corner shop')).getByRole('group', { name: 'Actions' });
	for (const name of ['Link', 'Delete']) {
		const button = actions.getByRole('button', { name, exact: true });
		await expect(button).toBeDisabled();
		await expect(button).toHaveAccessibleDescription('Needs a connection');
	}
	await expect(actions.getByRole('button', { name: 'Edit', exact: true })).toBeEnabled();
	await expect(actions.getByText('Needs a connection')).toHaveCount(1);
	await context.setOffline(false);
});
