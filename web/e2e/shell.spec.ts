import { origin } from './seed';
import { signIn, signInNew } from './helpers';
import { expect, test } from './fixtures';

// The phone projects use the Pixel 7 viewport, the desktop ones 1280 px wide.
test('the shell shows a tab bar on phones and a sidebar on desktop', async ({ page }, info) => {
	const phone = info.project.name.startsWith('phone');
	await signIn(page, 'Jordan', '/splits');
	const nav = page.getByRole('navigation', { name: 'Main' });
	await expect(nav).toHaveCount(1);
	await expect(nav).toBeVisible();

	if (phone) {
		// Four places and Add in the middle, each with an icon; Overview's
		// name carries the waiting count when there is one.
		const links = nav.getByRole('link');
		await expect(links).toHaveCount(5);
		for (const [i, name] of [
			/^Overview(, \d+ waiting(, \d+ alerts?)?)?$/,
			/^Accounts$/,
			/^Add a bill$/,
			/^Finance day$/,
			/^Bills$/
		].entries()) {
			await expect(links.nth(i)).toHaveAccessibleName(name);
		}
	} else {
		// Groups live on Profile, not in the sidebar. Overview carries the
		// waiting count when there is one.
		await expect(nav.locator('a:not([href*="/splits?group="])')).toHaveText([
			/^Overview\s*\d*\s*$/,
			'Accounts',
			'Income',
			'Bills',
			'Splits',
			'Finance day',
			'History',
			'Profile'
		]);
		await expect(nav.getByRole('heading', { name: 'Groups' })).toHaveCount(0);
		await expect(nav.getByRole('link', { name: 'New group' })).toHaveCount(0);
	}
	// On the phone Bills is current, with Splits in its tabs. On desktop Jordan is in several groups,
	// so the group shown under Splits is current instead, as an account is
	// under Accounts.
	if (phone) {
		await expect(nav.getByRole('link', { name: 'Bills' })).toHaveAttribute('aria-current', 'page');
	} else await expect(nav.locator('a[href*="/splits?group="][aria-current="page"]')).toHaveCount(1);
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

	// On a phone, Profile, Income, History and Help open from the person's initial.
	const me = page.getByRole('button', { name: 'Your menu' });
	if (phone) {
		await me.click();
		const menu = page.getByRole('dialog', { name: 'Your menu' });
		for (const name of ['Profile', 'Income', 'History', 'Help']) {
			await expect(menu.getByRole('link', { name, exact: true })).toBeVisible();
		}
		await menu.getByRole('link', { name: 'Profile', exact: true }).click();
		await expect(page).toHaveURL(/\/profile$/);
		await expect(menu).toBeHidden();
	} else {
		await expect(me).toHaveCount(0);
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

test('Accounts is current on an account screen', async ({ page }, info) => {
	test.skip(!info.project.name.startsWith('phone'), 'the tab bar shows only on phones');
	await signInNew(page, info, 'Shell accounts');
	const { today } = await (await page.request.get('/api/v1/me')).json();
	const made = await page.request.post('/api/v1/accounts', {
		headers: origin,
		data: { name: 'Shell cash', kind: 'savings', startingBalanceCents: 1000, startingOn: today }
	});
	const { id } = await made.json();
	await page.goto(`/accounts/${id}`);
	const nav = page.getByRole('navigation', { name: 'Main' });
	await expect(nav.getByRole('link', { name: 'Accounts', exact: true })).toHaveAttribute(
		'aria-current',
		'page'
	);
});

test('the shell reads the suggestions count where no page does', async ({ page }) => {
	await signIn(page, 'Jordan', '/splits');
	const reads: string[] = [];
	page.on('request', (r) => {
		const path = new URL(r.url()).pathname;
		if (path === '/api/v1/suggestions' || path === '/api/v1/attention') reads.push(path);
	});

	// Overview reads the suggestions, and its own answer holds the alerts and
	// warnings; the sidebar takes its count from them, with no read of its own.
	await page.goto('/overview');
	await page.waitForLoadState('networkidle');
	expect(reads).toHaveLength(1);

	// Elsewhere the shell reads it: the sidebar on desktop, the Overview tab
	// on a phone.
	reads.length = 0;
	await page.goto('/profile');
	await page.waitForLoadState('networkidle');
	expect(reads.sort()).toEqual(['/api/v1/attention', '/api/v1/suggestions']);
});
