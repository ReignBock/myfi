import { expect, test } from './fixtures';
import { signIn } from './helpers';
import { ok, origin } from './seed';

test('person lands on splits', async ({ page }) => {
	await signIn(page, 'Jordan');
	// With a group, the page adds the group and month to the address.
	await expect(page).toHaveURL(/\/splits(\?group=\d+&month=\d{4}-\d{2})?$/);
	// The header names the group, or reads Splits with no group yet.
	await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
});

test('outsider sees no access', async ({ page }) => {
	await signIn(page, 'Outsider');
	await expect(page).toHaveURL(/\/no-access$/);
	await expect(
		page.getByText("You don't have access to myFi. Ask the person who runs it to add you.")
	).toBeVisible();
	await expect(page.getByRole('navigation', { name: 'Main' })).toHaveCount(0);
	await expect(page.getByRole('link', { name: 'Sign in with another account' })).toHaveAttribute(
		'href',
		'/auth/login'
	);
});

test('admin lands on admin', async ({ page }) => {
	await signIn(page, 'Admin Avery');
	await expect(page).toHaveURL(/\/admin$/);
	await expect(page.getByRole('heading', { name: 'People', level: 1 })).toBeVisible();
	await expect(page.getByRole('navigation', { name: 'Main' })).toHaveCount(0);
});

test('signed out landing offers sign in', async ({ page }) => {
	await page.goto('/');
	await expect(page.getByRole('heading', { name: 'myFi' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toHaveAttribute(
		'href',
		'/auth/login'
	);
});

test('profile shows the person and their groups', async ({ page }, info) => {
	await signIn(page, 'Jordan', '/profile');
	await expect(page.getByRole('heading', { name: 'Jordan' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Help' })).toHaveAttribute('href', '/help');
	await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();

	const name = `Maple ${info.project.name}`;
	const id = await page.evaluate(async (name) => {
		const res = await fetch('/api/v1/groups', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ name })
		});
		return ((await res.json()) as { id: number }).id;
	}, name);
	await page.reload();
	await expect(page.getByRole('main').getByRole('link', { name })).toHaveAttribute(
		'href',
		`/groups/${id}/settings`
	);
	if (!info.project.name.startsWith('phone')) {
		await expect(
			page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name })
		).toHaveAttribute('href', `/splits?group=${id}`);
	}
});

// page.route does not see requests the service worker answers, so tests that
// fake the network keep the worker out.
test.describe('with a faked network', () => {
	test.use({ serviceWorkers: 'block' });

	test('profile says the groups could not be loaded when the server fails', async ({ page }) => {
		await signIn(page, 'Jordan', '/profile');
		await page.route('**/api/v1/groups', (route) =>
			route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"title":"x"}' })
		);
		await page.reload();
		const main = page.getByRole('main');
		await expect(main.getByText('Groups could not be loaded.')).toBeVisible();
		await expect(main.getByText('You are not in a group yet.')).toHaveCount(0);

		// Try again asks once more, and the server now answers.
		await page.unroute('**/api/v1/groups');
		await main.getByRole('button', { name: 'Try again' }).click();
		await expect(main.getByText('Groups could not be loaded.')).toHaveCount(0);
		await expect(main.getByRole('link', { name: 'New group' })).toBeVisible();
	});

	test('a 401 the sign-in guard holds back offers Sign in again', async ({ page }, info) => {
		await signIn(page, 'Jordan', '/profile');
		const group = await ok<{ id: number }>(
			await page.request.post('/api/v1/groups', {
				headers: origin,
				data: { name: `Ended ${info.project.name} ${Date.now()}` }
			})
		);
		// Sign-in started a moment ago, so the guard holds the next redirect back.
		await page.evaluate(() => sessionStorage.setItem('myfi.loginRedirectAt', String(Date.now())));
		await page.route('**/api/v1/groups/*', (route) =>
			route.fulfill({ status: 401, contentType: 'application/problem+json', body: '{"title":"x"}' })
		);
		const path = `/splits?group=${group.id}`;
		await page.goto(path);
		const main = page.getByRole('main');
		await expect(main.getByText('This month could not be loaded.')).toBeVisible();
		await expect(main.getByText('Your sign-in has ended.')).toBeVisible();
		await expect(main.getByRole('link', { name: 'Sign in again' })).toHaveAttribute(
			'href',
			`/auth/login?return=${encodeURIComponent(path)}`
		);
		await expect(main.getByRole('button', { name: 'Try again' })).toHaveCount(0);
	});

	test('landing says myFi is unreachable when /me answers 500', async ({ page }) => {
		await page.route('**/api/v1/me', (route) =>
			route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"title":"x"}' })
		);
		await page.goto('/');
		await expect(page.getByText('myFi is not reachable right now.')).toBeVisible();
		await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toHaveCount(0);

		// Try again asks once more: the server now answers 401, which means signed out.
		await page.unroute('**/api/v1/me');
		await page.getByRole('button', { name: 'Try again' }).click();
		await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();
	});

	test('landing says myFi is unreachable when the request fails', async ({ page }) => {
		await page.route('**/api/v1/me', (route) => route.abort());
		await page.goto('/');
		await expect(page.getByText('myFi is not reachable right now.')).toBeVisible();
		await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
	});
});

test('theme override persists after reload', async ({ page }, info) => {
	const dark = info.project.name.endsWith('dark');
	const other = dark ? 'Light' : 'Dark';
	await signIn(page, 'Jordan', '/profile');
	await expect(page.locator('html')).toHaveAttribute('data-theme', dark ? 'dark' : 'light');
	await expect(page.getByRole('radio', { name: 'Auto' })).toBeChecked();

	await page.getByRole('radio', { name: other }).check();
	await expect(page.locator('html')).toHaveAttribute('data-theme', other.toLowerCase());

	await page.reload();
	await expect(page.locator('html')).toHaveAttribute('data-theme', other.toLowerCase());
	await expect(page.getByRole('radio', { name: other })).toBeChecked();
});

test('sign out returns to landing', async ({ page }) => {
	await signIn(page, 'Jordan', '/profile');
	await page.getByRole('button', { name: 'Sign out' }).click();
	await expect(page).toHaveURL(/\/$/);
	await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();

	const status = await page.evaluate(async () => (await fetch('/api/v1/me')).status);
	expect(status).toBe(401);
});
