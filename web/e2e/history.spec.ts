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
	await expect(settled.getByRole('heading', { name: label(last) })).toBeVisible();
	await expect(settled.getByText(/^Settled by Jordan on \d{1,2} \w+ \d{4}$/)).toBeVisible();
	await expect(settled.getByText('Casey paid Jordan $50')).toBeVisible();

	const changes = page.getByRole('region', { name: 'Changes' });
	await expect(changes.getByText(`Jordan settled ${label(last)}`)).toBeVisible();
	// The bill is in a settled month, so its entry has no edit link.
	await expect(changes.getByText('Jordan added Groceries')).toBeVisible();
	await expect(changes.getByRole('link', { name: 'Jordan added Groceries' })).toHaveCount(0);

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
	// Now the bill can be edited again: its entry links to the edit page.
	await expect(changes.getByRole('link', { name: 'Jordan added Groceries' })).toHaveAttribute(
		'href',
		new RegExp(`^/bills/\\d+\\?group=${s.groupId}&month=${last}$`)
	);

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
	await expect(settled.getByRole('heading', { name: label(older) })).toBeVisible();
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
