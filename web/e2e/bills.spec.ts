import { expect, test } from './fixtures';
import {
	addBill,
	addRecurring,
	closeSeeds,
	monthBefore,
	monthName,
	ok,
	origin,
	seedGroup,
	type Seed
} from './seed';

test.afterEach(closeSeeds);

type Bill = { id: number; payee: string; portions: { personId: number; bp: number }[] };
type Recurring = { id: number; expectedCents: number };

function splitsURL(s: Seed, month: string): RegExp {
	return new RegExp(`/splits\\?group=${s.groupId}&month=${month}$`);
}

async function billsOf(s: Seed, request: Seed['casey'], month: string): Promise<Bill[]> {
	const view = await ok<{ bills: Bill[] }>(
		await request.get(`/api/v1/groups/${s.groupId}/months/${month}`)
	);
	return view.bills;
}

test('add bill on phone in four taps after amount', async ({ page, browser }, info) => {
	test.skip(
		!info.project.name.startsWith('phone'),
		'Quick entry is the phone flow; the other tests cover the form on desktop.'
	);
	const s = await seedGroup(page, browser, info, 'Quick');
	const month = s.today.slice(0, 7);
	await page.goto(`/add?group=${s.groupId}`);

	// The amount field has focus on load and brings up the number keyboard.
	const amount = page.getByLabel('Amount');
	await expect(amount).toBeFocused();
	await expect(amount).toHaveAttribute('inputmode', 'decimal');
	await page.keyboard.type('42.50');
	await page.getByLabel('Payee').tap();
	await page.keyboard.type('Corner Market');
	await page.getByRole('button', { name: 'Save' }).tap();

	await expect(page).toHaveURL(splitsURL(s, month));
	const row = page.getByRole('link', { name: /Corner Market/ }).filter({ visible: true });
	await expect(row).toHaveCount(1);
	await expect(row).toContainText('$42.50');
	// The tab bar's Add link now opens this group.
	await expect(
		page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Add' })
	).toHaveAttribute('href', `/add?group=${s.groupId}`);
	await expect(page.getByText('Casey pays Jordan $21.25')).toBeVisible();
});

test('override split for one bill', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Override');
	const month = s.today.slice(0, 7);
	await page.goto(`/add?group=${s.groupId}`);

	await page.getByLabel('Amount').fill('100');
	await page.getByLabel('Payee').fill('Hardware Store');
	await page.getByLabel('Change split for this bill').check();
	const split = page.getByRole('group', { name: 'Split for this bill' });
	await expect(split.getByLabel('Jordan')).toHaveValue('50');
	await split.getByLabel('Jordan').fill('25');
	await expect(split.getByText('Total 75%')).toBeVisible();
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByText('The percentages must add up to 100%.')).toBeVisible();
	await expect(page).toHaveURL(/\/add\?/);

	await split.getByLabel('Casey').fill('75');
	await expect(split.getByText('Total 100%')).toBeVisible();
	await page.getByRole('button', { name: 'Save' }).click();

	await expect(page).toHaveURL(splitsURL(s, month));
	await expect(page.getByText('Casey pays Jordan $75')).toBeVisible();
	const bill = (await billsOf(s, page.request, month)).find((b) => b.payee === 'Hardware Store');
	expect(bill?.portions).toHaveLength(2);
	expect(bill?.portions).toEqual(
		expect.arrayContaining([
			{ personId: s.jordanId, bp: 2500 },
			{ personId: s.caseyId, bp: 7500 }
		])
	);

	// The edit form opens with the changed split, and Delete asks first.
	await page
		.getByRole('link', { name: /Hardware Store/ })
		.filter({ visible: true })
		.click();
	await expect(page.getByLabel('Change split for this bill')).toBeChecked();
	await expect(split.getByLabel('Casey')).toHaveValue('75');
	await page.getByRole('button', { name: 'Delete' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByText('Delete this bill?')).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await dialog.getByRole('button', { name: 'Delete' }).click();
	await expect(page).toHaveURL(splitsURL(s, month));
	await expect(page.getByText(`Nobody owes anything for ${monthName(month)}.`)).toBeVisible();
});

test('record actual and accept new expected amount', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Actual');
	const month = s.today.slice(0, 7);
	const recurring = await addRecurring(page.request, s, 'Electric', s.jordanId, 18000, month);
	await page.goto(`/splits?group=${s.groupId}&month=${month}`);
	await page
		.getByRole('link', { name: /Electric/ })
		.filter({ visible: true })
		.click();

	await expect(page.getByText('Expected $180')).toBeVisible();
	await page.getByLabel('Actual amount').fill('212');
	await page.getByLabel('Comment').fill('Rate went up this month');
	await page.getByRole('button', { name: 'Save' }).click();

	await expect(page.getByText('Use $212 as the expected amount from now on?')).toBeVisible();
	await page.getByRole('button', { name: 'Yes' }).click();
	await expect(page).toHaveURL(splitsURL(s, month));
	await expect(page.getByText('+$32').filter({ visible: true })).toHaveCount(1);

	const list = await ok<Recurring[]>(
		await page.request.get(`/api/v1/groups/${s.groupId}/recurring-bills`)
	);
	expect(list.find((r) => r.id === recurring.id)?.expectedCents).toBe(21200);
});

test('settled bill is read-only', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Locked');
	const last = monthBefore(s.today);
	await addBill(page.request, s, 'Groceries', s.jordanId, 10000, `${last}-15`);
	const view = await ok<{ version: string }>(
		await page.request.get(`/api/v1/groups/${s.groupId}/months/${last}`)
	);
	await ok(
		await page.request.post(`/api/v1/groups/${s.groupId}/months/${last}/settle`, {
			headers: origin,
			data: { version: view.version }
		})
	);

	await page.goto(`/splits?group=${s.groupId}&month=${last}`);
	await page
		.getByRole('link', { name: /Groceries/ })
		.filter({ visible: true })
		.click();
	await expect(
		page.getByText(`${monthName(last)} is settled. Reopen it in History to change this bill.`)
	).toBeVisible();
	await expect(page.getByText('$100', { exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Save' })).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Delete' })).toHaveCount(0);
	await expect(page.getByRole('textbox')).toHaveCount(0);
});
