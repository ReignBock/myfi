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
		? ['Overview', 'Finance day', 'Splits', 'Add', 'Profile']
		: ['Overview', 'Accounts', 'Finance day', 'Splits', 'History', 'Profile'];
	// The sidebar also lists the person's groups and New group; only the fixed
	// links are checked here.
	await expect(nav.locator('a:not([href*="/splits?group="]):not([href="/groups/new"])')).toHaveText(
		labels
	);
	await expect(nav.getByRole('link', { name: 'Splits' })).toHaveAttribute('aria-current', 'page');
	if (!phone) {
		// All Suggestions hides under Overview's arrow until it is opened.
		const toggle = nav.getByRole('button', { name: 'Overview links' });
		await expect(toggle).toHaveAttribute('aria-expanded', 'false');
		await toggle.click();
		await expect(toggle).toHaveAttribute('aria-expanded', 'true');
		await expect(nav.getByRole('link', { name: /^All Suggestions/ })).toBeVisible();
		await toggle.click();
		await expect(nav.getByRole('link', { name: /^All Suggestions/ })).toHaveCount(0);
	}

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
	const nav = page.getByRole('navigation', { name: 'Main' });
	await nav.getByRole('link', { name: 'Finance day' }).click();
	await expect(page).toHaveURL(/\/finance-day$/);
	await expect(nav.getByRole('link', { name: 'Finance day' })).toHaveAttribute(
		'aria-current',
		'page'
	);
});

test('the theme follows the device and a stored choice wins', async ({ page }, info) => {
	const dark = info.project.name.endsWith('dark');
	await signIn(page, 'Jordan', '/splits');
	await expect(page.locator('html')).toHaveAttribute('data-theme', dark ? 'dark' : 'light');

	await page.evaluate((v) => localStorage.setItem('myfi.theme', v), dark ? 'light' : 'dark');
	await page.reload();
	await expect(page.locator('html')).toHaveAttribute('data-theme', dark ? 'light' : 'dark');
});

test('the sidebar theme button cycles Auto, Light and Dark', async ({ page }, info) => {
	test.skip(!info.project.name.startsWith('desktop'), 'the sidebar shows only on wide screens');
	const auto = info.project.name.endsWith('dark') ? 'dark' : 'light';
	await signIn(page, 'Jordan', '/profile');
	const html = page.locator('html');
	const nav = page.getByRole('navigation', { name: 'Main' });
	const button = nav.getByRole('button', { name: /^Theme: / });
	// Screen readers hear the new mode after each click; nothing before one.
	const said = nav.getByRole('status');
	await expect(said).toHaveText('');

	// Profile stays open, so its radios must follow each click.
	await expect(button).toHaveAccessibleName('Theme: Auto. Switch to Light.');
	await expect(page.getByRole('radio', { name: 'Auto' })).toBeChecked();
	for (const [mode, radio, theme] of [
		['Light', 'Light', 'light'],
		['Dark', 'Dark', 'dark'],
		['Auto', 'Auto', auto]
	] as const) {
		await button.click();
		await expect(button).toHaveAttribute('title', new RegExp(`^Theme: ${mode}\\.`));
		await expect(html).toHaveAttribute('data-theme', theme);
		await expect(said).toHaveText(`Theme: ${mode}.`);
		await expect(page.getByRole('radio', { name: radio })).toBeChecked();
	}

	await button.click();
	await expect(html).toHaveAttribute('data-theme', 'light');
	await page.reload();
	await expect(html).toHaveAttribute('data-theme', 'light');
	await expect(page.getByRole('radio', { name: 'Light' })).toBeChecked();
	await expect(button).toHaveAccessibleName('Theme: Light. Switch to Dark.');
});

test('the sidebar reads the suggestions count only where it shows', async ({ page }, info) => {
	const phone = info.project.name.startsWith('phone');
	await signIn(page, 'Jordan', '/splits');
	const reads: string[] = [];
	page.on('request', (r) => {
		if (new URL(r.url()).pathname === '/api/v1/suggestions') reads.push(r.url());
	});

	// Overview reads the list for its button; the sidebar takes its count from
	// that answer, with no read of its own.
	await page.goto('/overview');
	await page.waitForLoadState('networkidle');
	expect(reads).toHaveLength(1);

	// Elsewhere only the desktop sidebar reads it; a phone shows no count.
	reads.length = 0;
	await page.goto('/profile');
	await page.waitForLoadState('networkidle');
	expect(reads).toHaveLength(phone ? 0 : 1);
});
