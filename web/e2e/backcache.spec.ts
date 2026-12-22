import { expect, test } from './fixtures';
import { addBill, closeSeeds, seedGroup } from './seed';

// Playwright turns the back-forward cache off, and its headless shell has none.
// A real browser keeps one, so this file runs full Chromium with it on.
test.use({
	channel: 'chromium',
	launchOptions: { ignoreDefaultArgs: ['--disable-back-forward-cache'] }
});

test.afterEach(closeSeeds);

test('Back after sign-out shows nothing of the person who left', async ({
	page,
	browser
}, info) => {
	const s = await seedGroup(page, browser, info, 'Back cache');
	const name = s.name;
	await addBill(page.request, s, 'Back cache bill', s.jordanId, 432_187, s.today);
	const amount = '$4,321.87';

	await page.goto(`/splits?group=${s.groupId}&month=${s.today.slice(0, 7)}`);
	await expect(page.getByRole('heading', { name: new RegExp(name) })).toBeVisible();
	await expect(page.getByText(amount).filter({ visible: true }).first()).toBeVisible();
	await page.goto('/profile');
	await expect(page.getByRole('main').getByRole('link', { name })).toBeVisible();

	await page.getByRole('button', { name: 'Sign out' }).click();
	await page.waitForURL((u) => u.pathname === '/');
	await expect(page.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible();

	for (let i = 0; i < 2; i++) {
		// A page restored from the cache fires no load event, and reloads
		// itself (routes/+layout.svelte). That reload can abort the back
		// navigation before it commits, or detach the page it ran in; the page
		// shown after it is what counts.
		await page.goBack({ waitUntil: 'commit' }).catch((e: unknown) => {
			const m = String(e);
			if (!m.includes('ERR_ABORTED') && !m.includes('Not attached to an active page')) throw e;
		});
		await page.waitForLoadState('domcontentloaded');
		await expect(page.getByText(name)).toHaveCount(0);
		await expect(page.getByText(amount)).toHaveCount(0);
	}
});
