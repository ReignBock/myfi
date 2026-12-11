import { expect, test } from '@playwright/test';

test('home page loads with no console errors', async ({ page }) => {
	const errors: string[] = [];
	page.on('console', (msg) => {
		if (msg.type() === 'error') errors.push(msg.text());
	});
	page.on('pageerror', (err) => errors.push(err.message));

	await page.goto('/');
	await expect(page).toHaveTitle('myFi');
	await expect(page.getByRole('heading', { name: 'myFi' })).toBeVisible();
	expect(errors).toEqual([]);
});

test('unknown paths load the app', async ({ page }) => {
	await page.goto('/splits');
	await expect(page).toHaveTitle('myFi');
});

test('Jordan signs in through the fake provider', async ({ page }) => {
	await page.goto('/auth/login');
	await page.getByRole('link', { name: 'Jordan', exact: true }).click();
	await page.waitForURL('/');

	// The page's own requests carry the session cookie.
	const me = await page.evaluate(async () => {
		const res = await fetch('/api/v1/me');
		return { status: res.status, body: await res.json() };
	});
	expect(me.status).toBe(200);
	expect(me.body).toMatchObject({ kind: 'person', person: { name: 'Jordan' } });

	// An unsafe request from the page carries the page's Origin, which the
	// server accepts: the answer is about the body, not a 403.
	const status = await page.evaluate(async () => {
		const res = await fetch('/api/v1/groups', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: '{}'
		});
		return res.status;
	});
	expect([400, 422]).toContain(status);
});
