import { expect, test } from './fixtures';
import { rowAction, signIn } from './helpers';
import type { APIRequestContext } from '@playwright/test';
import { closeSeeds, ok, origin, signInOther } from './seed';

test.afterEach(closeSeeds);

// The four projects share one database and run in parallel. Sam is the one
// person this test changes, so only one project runs it.
/** Restores Sam's access through the admin API when it is removed. */
async function restoreSam(request: APIRequestContext): Promise<void> {
	const people = await ok<{ id: number; name: string; accessRemoved: boolean }[]>(
		await request.get('/api/v1/admin/people')
	);
	const sam = people.find((p) => p.name === 'Sam');
	if (sam?.accessRemoved) {
		await ok(
			await request.post(`/api/v1/admin/people/${sam.id}/restore-access`, { headers: origin })
		);
	}
}

test('admin removes and restores access', async ({ page, browser }, info) => {
	test.skip(
		info.project.name !== 'phone-dark',
		'Sam is shared by all projects: one project runs this'
	);

	await signIn(page, 'Admin Avery');
	// A failed earlier run may have left Sam removed.
	await restoreSam(page.request);
	await signInOther(browser, 'Sam');
	await page.reload();
	try {
		await expect(page.getByRole('heading', { name: 'People', level: 1 })).toBeVisible();
		await expect(
			page.getByText(
				'This is an administrator login. To use your own finances, sign in with your family account.'
			)
		).toBeVisible();

		// The new sign-in ID is required.
		await rowAction(page.getByRole('main'), 'Sam', 'Relink');
		const relink = page.getByRole('dialog', { name: 'Relink Sam?' });
		await relink.getByRole('button', { name: 'Relink', exact: true }).click();
		await expect(relink.getByText('Enter the new sign-in ID.')).toBeVisible();
		await expect(relink.getByLabel('New sign-in ID')).toHaveAttribute('aria-invalid', 'true');
		await relink.getByRole('button', { name: 'Cancel' }).click();

		await rowAction(page.getByRole('main'), 'Sam', 'Remove access');
		const dialog = page.getByRole('dialog', { name: 'Remove access for Sam?' });
		await dialog.getByRole('button', { name: 'Remove access' }).click();
		await expect(dialog).toBeHidden();

		const other = await browser.newContext();
		const samPage = await other.newPage();
		await signIn(samPage, 'Sam');
		await expect(samPage).toHaveURL(/\/no-access$/);
		await other.close();

		await rowAction(page.getByRole('main'), 'Sam', 'Restore access');
		await page
			.getByRole('dialog', { name: 'Restore access for Sam?' })
			.getByRole('button', { name: 'Restore access' })
			.click();
		await expect(
			page.getByRole('row').filter({ hasText: 'Sam' }).getByText('Access removed')
		).toHaveCount(0);

		const again = await browser.newContext();
		const samAgain = await again.newPage();
		await signIn(samAgain, 'Sam');
		await expect(samAgain).toHaveURL(/\/splits/);
		await again.close();

		await page.getByRole('link', { name: 'Log' }).click();
		await expect(page.getByText('Access removed for Sam').first()).toBeVisible();
	} finally {
		await restoreSam(page.request);
	}
});

test('admin pages show no amounts', async ({ page }) => {
	await signIn(page, 'Admin Avery');
	for (const name of ['People', 'Health', 'Log']) {
		await page.getByRole('link', { name, exact: true }).click();
		await expect(page.getByRole('heading', { name, exact: true, level: 1 })).toBeVisible();
		await page.waitForLoadState('networkidle');
		const text = await page.locator('body').innerText();
		expect(text).not.toContain('$');
	}
	await expect(page.getByRole('navigation', { name: 'Main' })).toHaveCount(0);
});

test('person visiting /admin sees not found', async ({ page }) => {
	const adminCalls: string[] = [];
	page.on('request', (req) => {
		if (new URL(req.url()).pathname.startsWith('/api/v1/admin')) adminCalls.push(req.url());
	});
	await signIn(page, 'Jordan');
	await page.goto('/admin');
	await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Splits' })).toHaveAttribute('href', '/splits');
	await expect(page.getByRole('link', { name: 'People' })).toHaveCount(0);
	expect(adminCalls).toEqual([]);
});

test('admin opening a person page goes to the admin pages', async ({ page }) => {
	await signIn(page, 'Admin Avery');
	for (const path of ['/splits', '/profile']) {
		await page.goto(path);
		await expect(page).toHaveURL(/\/admin$/);
		await expect(page.getByRole('heading', { name: 'People', level: 1 })).toBeVisible();
		await expect(page.getByText('Groups could not be loaded.')).toHaveCount(0);
	}
	await expect(
		page.getByRole('navigation', { name: 'Administration' }).getByRole('link', { name: 'People' })
	).toHaveAttribute('aria-current', 'page');
});

test.describe('the log', () => {
	// The service worker would answer in place of the faked pages.
	test.use({ serviceWorkers: 'block' });

	test('older entries load on scrolling, and a failed load can be tried again', async ({
		page
	}) => {
		await signIn(page, 'Admin Avery');
		// 80 made-up entries, newest first, in two pages.
		let failing = true;
		await page.route('**/api/v1/admin/log?*', (route) => {
			const before = Number(new URL(route.request().url()).searchParams.get('before') ?? 81);
			if (before < 81 && failing) return route.abort();
			const ids = Array.from({ length: Math.min(50, before - 1) }, (_, i) => before - 1 - i);
			return route.fulfill({
				json: {
					entries: ids.map((id) => ({
						id,
						at: '2026-12-01T10:00:00Z',
						adminName: 'Admin Avery',
						action: 'person.relinked',
						targetPersonId: null
					})),
					nextBefore: before > 51 ? before - 50 : null
				}
			});
		});
		await page.goto('/admin/log');
		const rows = page.getByRole('row').filter({ hasText: 'Sign-in ID changed' });
		await expect(rows).toHaveCount(50);

		await rows.last().scrollIntoViewIfNeeded();
		const again = page.getByRole('button', { name: 'Try again' });
		await expect(again).toBeVisible();
		await expect(rows).toHaveCount(50);
		failing = false;
		await again.click();
		await expect(rows).toHaveCount(80);
		await expect(again).toHaveCount(0);
	});
});
