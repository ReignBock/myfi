import { expect, test } from './fixtures';
import { signIn } from './helpers';

test('person lands on splits', async ({ page }) => {
	await signIn(page, 'Jordan');
	await expect(page).toHaveURL(/\/splits$/);
	await expect(page.getByRole('heading', { name: 'Splits' })).toBeVisible();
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
	await expect(page.getByRole('heading', { name: 'Admin' })).toBeVisible();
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

test('profile shows the person and their groups', async ({ page }) => {
	await signIn(page, 'Jordan', '/profile');
	await expect(page.getByRole('heading', { name: 'Jordan' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Help' })).toHaveAttribute('href', '/help');
	await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
});

test('theme override persists after reload', async ({ page }, info) => {
	const dark = info.project.name.endsWith('dark');
	const other = dark ? 'Light' : 'Dark';
	await signIn(page, 'Jordan', '/profile');
	await expect(page.locator('html')).toHaveAttribute('data-theme', dark ? 'dark' : 'light');
	await expect(page.getByRole('radio', { name: 'System' })).toBeChecked();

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
