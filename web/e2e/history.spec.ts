import type { APIRequestContext } from '@playwright/test';
import { expect, test } from './fixtures';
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
	await expect(changes.getByText(`Jordan settled ${label(last)}`)).toBeVisible();
	// The bill is in a settled month: its entry still links to the bill,
	// whose page shows it read-only.
	const groceries = changes.getByRole('link', { name: 'Jordan added Groceries' });
	await expect(groceries).toHaveAttribute(
		'href',
		new RegExp(`^/bills/\\d+\\?group=${s.groupId}&month=${last}$`)
	);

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
	await expect(changes.getByText(`Jordan reopened ${label(last)}`)).toBeVisible();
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
	await expect(
		changes.getByText(`Jordan renamed the group from ${before} to ${after}`)
	).toBeVisible();
	await expect(changes.getByText(`Jordan created the group ${before}`)).toBeVisible();
	await expect(
		changes.getByText(/Casey added Casey to the group|Jordan added Casey to the group/)
	).toBeVisible();
	await expect(changes.getByText('(AI)')).toHaveCount(0);
});

test('Profile opens the group history', async ({ page, browser }, info) => {
	await seedGroup(page, browser, info, 'Profile history');
	await page.goto('/profile');
	await page.getByRole('link', { name: 'Group history' }).click();
	await expect(page).toHaveURL(/\/history$/);
	await expect(page.getByRole('heading', { name: 'History', level: 1 })).toBeVisible();
});
