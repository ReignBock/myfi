import { signIn } from './helpers';
import { expect, test } from './fixtures';

// The phone projects use the Pixel 7 viewport, the desktop ones 1280 px wide.
test('the shell shows a tab bar on phones and a sidebar on desktop', async ({ page }, info) => {
	const phone = info.project.name.startsWith('phone');
	await signIn(page, 'Jordan', '/splits');
	const nav = page.getByRole('navigation', { name: 'Main' });
	await expect(nav).toHaveCount(1);
	await expect(nav).toBeVisible();

	const labels = phone
		? ['Overview', 'Finance day', 'Splits', 'Add', 'History', 'Profile']
		: ['Overview', 'Finance day', 'Splits', 'History', 'Profile'];
	// The sidebar also lists the person's groups and New group; only the fixed
	// links are checked here.
	await expect(nav.locator('a:not([href*="/splits?group="]):not([href="/groups/new"])')).toHaveText(
		labels
	);
	await expect(nav.getByRole('link', { name: 'Splits' })).toHaveAttribute('aria-current', 'page');

	const box = await nav.boundingBox();
	if (phone) {
		// A bar along the bottom edge.
		expect(box!.width).toBeGreaterThan(300);
		expect(box!.y + box!.height).toBeCloseTo(page.viewportSize()!.height, 0);
	} else {
		// A column on the left edge.
		expect(box!.x).toBe(0);
		expect(box!.width).toBeLessThan(300);
	}
});

test('a link opens its page and takes the active mark', async ({ page }) => {
	await signIn(page, 'Jordan', '/splits');
	await page
		.getByRole('navigation', { name: 'Main' })
		.getByRole('link', { name: 'History' })
		.click();
	await expect(page).toHaveURL(/\/history$/);
	await expect(page.getByRole('heading', { name: 'History' })).toBeVisible();
	await expect(
		page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'History' })
	).toHaveAttribute('aria-current', 'page');
});

test('the theme follows the device and a stored choice wins', async ({ page }, info) => {
	const dark = info.project.name.endsWith('dark');
	await signIn(page, 'Jordan', '/splits');
	await expect(page.locator('html')).toHaveAttribute('data-theme', dark ? 'dark' : 'light');

	await page.evaluate((v) => localStorage.setItem('myfi.theme', v), dark ? 'light' : 'dark');
	await page.reload();
	await expect(page.locator('html')).toHaveAttribute('data-theme', dark ? 'light' : 'dark');
});
