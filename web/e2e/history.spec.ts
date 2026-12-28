import type { APIRequestContext, Locator } from '@playwright/test';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { changeLine } from './history';
import {
	addBill,
	closeSeeds,
	monthBefore,
	monthName,
	ok,
	origin,
	seedGroup,
	type Seed
} from './seed';

test.afterEach(closeSeeds);

function label(month: string): string {
	return `${monthName(month)} ${month.slice(0, 4)}`;
}

async function settle(request: APIRequestContext, s: Seed, month: string) {
	const view = await ok<{ version: string }>(
		await request.get(`/api/v1/groups/${s.groupId}/months/${month}`)
	);
	await ok(
		await request.post(`/api/v1/groups/${s.groupId}/months/${month}/settle`, {
			headers: origin,
			data: { version: view.version }
		})
	);
}

test('reopen latest month', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Reopen');
	const jordan = page.request;
	const last = monthBefore(s.today);
	await addBill(jordan, s, 'Groceries', s.jordanId, 10000, `${last}-15`);
	await settle(jordan, s, last);

	await page.goto(`/history?group=${s.groupId}`);
	const settled = page.getByRole('region', { name: 'Settled months' });
	await expect(
		settled.getByRole('cell', { name: new RegExp(`^${label(last)}\\s*Settled by`) })
	).toBeVisible();
	await expect(
		settled.getByText(/^Settled by Jordan on [A-Z][a-z]{2} \d{1,2}, \d{4}$/)
	).toBeVisible();
	await expect(settled.getByText('Casey paid Jordan $50')).toBeVisible();

	const changes = page.getByRole('region', { name: 'Changes' });
	const place = `Reopen ${info.project.name}`;
	await expect(changeLine(changes, `Settled ${label(last)}`, place)).toContainText(
		'Casey paid Jordan $50'
	);
	// The bill is in a settled month: its entry still links to the bill,
	// whose page shows it read-only.
	// Its payment is a line of its own.
	const [added, paid] = ['Added', 'Paid'].map((what) =>
		changeLine(changes, `${what} Groceries`, place)
	) as [Locator, Locator];
	await expect(added).toHaveCount(1);
	await expect(paid).toHaveCount(1);
	const groceries = added.getByRole('link', { name: 'Groceries' });
	await expect(groceries).toHaveAttribute('href', /^\/bills\/\d+$/);
	await expect(paid).toContainText('$100');

	const reopen = settled.getByRole('button', { name: `Reopen ${label(last)}` });
	await reopen.click();
	const dialog = page.getByRole('dialog', { name: `Reopen ${label(last)}?` });
	await expect(dialog).toBeVisible();
	await expect(
		dialog.getByText('Its bills can be changed again, and it must be settled again.')
	).toBeVisible();

	// Escape closes it and focus goes back to the button.
	await page.keyboard.press('Escape');
	await expect(dialog).toBeHidden();
	await expect(reopen).toBeFocused();

	await reopen.click();
	await dialog.getByRole('button', { name: 'Reopen' }).click();
	await expect(dialog).toBeHidden();
	await expect(settled.getByText('No months are settled yet.')).toBeVisible();
	await expect(changeLine(changes, `Reopened ${label(last)}`, place)).toContainText('Jordan');
	// The reload keeps the link.
	await expect(groceries).toBeVisible();

	const months = await ok<{ month: string; settled: boolean }[]>(
		await jordan.get(`/api/v1/groups/${s.groupId}/months`)
	);
	expect(months.find((m) => m.month === last)?.settled).toBe(false);

	await page.goto(`/splits?group=${s.groupId}&month=${last}`);
	await expect(page.getByRole('button', { name: `Mark ${monthName(last)} settled` })).toBeVisible();
});

test('older months have no reopen button', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Older');
	const jordan = page.request;
	const last = monthBefore(s.today);
	const older = monthBefore(`${last}-01`);
	await addBill(jordan, s, 'Rent', s.caseyId, 20000, `${older}-10`);
	await addBill(jordan, s, 'Groceries', s.jordanId, 10000, `${last}-15`);
	await settle(jordan, s, older);
	await settle(jordan, s, last);

	await page.goto(`/history?group=${s.groupId}`);
	const settled = page.getByRole('region', { name: 'Settled months' });
	await expect(
		settled.getByRole('cell', { name: new RegExp(`^${label(older)}\\s*Settled by`) })
	).toBeVisible();
	await expect(settled.getByText('Jordan paid Casey $100')).toBeVisible();
	await expect(settled.getByRole('button', { name: `Reopen ${label(last)}` })).toBeVisible();
	await expect(settled.getByRole('button', { name: `Reopen ${label(older)}` })).toHaveCount(0);
	await expect(settled.getByRole('button', { name: /Reopen/ })).toHaveCount(1);

	// The server refuses an older month too.
	const res = await jordan.post(`/api/v1/groups/${s.groupId}/months/${older}/reopen`, {
		headers: origin
	});
	expect(res.status()).toBe(409);
});

test('renaming a group shows in Changes', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Rename');
	const before = `Rename ${info.project.name}${info.retry ? ` retry ${info.retry}` : ''}`;
	const after = `${before} Home`;
	await ok(
		await page.request.patch(`/api/v1/groups/${s.groupId}`, {
			headers: origin,
			data: { name: after }
		})
	);

	await page.goto(`/history?group=${s.groupId}`);
	const changes = page.getByRole('region', { name: 'Changes' });
	// The old name and the new one show on the line, with who and where.
	const renamed = changeLine(changes, `Changed ${after} Group`);
	await expect(renamed).toContainText(`Name from ${before} to ${after}`);
	await expect(renamed).toContainText('Jordan');
	await expect(changeLine(changes, `Added ${before} Group`)).toBeVisible();
	await expect(changeLine(changes, 'Added Casey Group member', after)).toBeVisible();
	await expect(changes.getByRole('button', { name: 'AI', exact: true })).toHaveCount(0);
});

test('History holds every place, and a line with several changes opens', async ({ page }, info) => {
	// Someone new: an account would change where the shared Jordan lands.
	await signInNew(page, info, 'Everything');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const post = async (path: string, data: object) =>
		ok(await page.request.post(path, { headers: origin, data }));
	await post('/api/v1/groups', { name: 'Everything group' });
	await post('/api/v1/accounts', {
		name: 'Everything cash',
		kind: 'checking',
		startingBalanceCents: 5000,
		startingOn: today
	});
	await ok(
		await page.request.put('/api/v1/me/finance-days', { headers: origin, data: { days: [1, 15] } })
	);
	await page.goto('/history');
	const changes = page.getByRole('region', { name: 'Changes' });
	await expect(changes.getByRole('heading', { name: 'Today', level: 3 })).toBeVisible();
	await expect(changeLine(changes, 'Changed Finance days')).toContainText('Profile');
	await expect(changeLine(changes, 'Added Everything group Group')).toBeVisible();

	const account = changeLine(changes, 'Added Everything cash Account');
	await expect(account.getByRole('table')).toHaveCount(0);
	await account.getByRole('button', { name: /^Details for Added Everything cash/ }).click();
	await expect(account.getByRole('row', { name: 'Kind Checking' })).toBeVisible();
	await expect(account.getByRole('row', { name: /^Balance on .* \$50$/ })).toBeVisible();

	// Profile lists its own changes only.
	await page.goto('/profile');
	const own = page.getByRole('region', { name: 'Changes' });
	await expect(changeLine(own, 'Changed Finance days')).toContainText('1, 15');
	await expect(own.getByText('Everything group')).toHaveCount(0);
	await expect(own.getByText('Everything cash')).toHaveCount(0);
});

test.describe('scrolling', () => {
	// The service worker would answer in place of the failed load.
	test.use({ serviceWorkers: 'block' });

	test('older changes load on scrolling, and a failed load can be tried again', async ({
		page
	}, info) => {
		await signInNew(page, info, 'Scroller');
		// More than two pages of 50.
		for (let i = 0; i < 110; i++) {
			await ok(
				await page.request.put('/api/v1/me/finance-days', {
					headers: origin,
					data: { days: [(i % 28) + 1] }
				})
			);
		}
		await page.goto('/history');
		const changes = page.getByRole('region', { name: 'Changes' });
		const lines = changes.getByRole('listitem');
		await expect(lines).toHaveCount(50);

		await page.route('**/api/v1/history?cursor=*', (route) => route.abort());
		await lines.last().scrollIntoViewIfNeeded();
		const again = changes.getByRole('button', { name: 'Try again' });
		await expect(again).toBeVisible();
		await page.unroute('**/api/v1/history?cursor=*');
		await again.click();
		await expect(lines).toHaveCount(100);

		await lines.last().scrollIntoViewIfNeeded();
		await expect(lines).toHaveCount(110);
		await expect(changes.getByRole('button', { name: 'Try again' })).toHaveCount(0);
	});
});
