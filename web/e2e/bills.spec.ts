import { expect, test } from './fixtures';
import {
	addBill,
	addMonthlyBill,
	closeSeeds,
	monthBefore,
	monthName,
	ok,
	origin,
	seedGroup,
	signInOther,
	type Seed
} from './seed';
import { longDay, openRow, rowAction, transactionRow } from './helpers';

test.afterEach(closeSeeds);

type Bill = {
	billTypeId: number;
	payerId: number;
	name: string;
	portions: { personId: number; bp: number }[];
	expectedCents?: number;
	actualCents?: number;
	billId?: number;
};
type Listed = { id: number; name: string; expectedCents?: number };

function splitsURL(s: Seed, month: string): RegExp {
	return new RegExp(`/splits\\?group=${s.groupId}&month=${month}$`);
}

async function billsOf(s: Seed, request: Seed['casey'], month: string): Promise<Bill[]> {
	const view = await ok<{ bills: Bill[] }>(
		await request.get(`/api/v1/groups/${s.groupId}/months/${month}`)
	);
	return view.bills;
}

test('add a paid bill from Splits on a phone', async ({ page, browser }, info) => {
	test.skip(
		!info.project.name.startsWith('phone'),
		'Quick entry is the phone flow; the other tests cover the form on desktop.'
	);
	const s = await seedGroup(page, browser, info, 'Quick');
	const month = s.today.slice(0, 7);
	await page.goto(`/splits?group=${s.groupId}`);
	await page.getByRole('link', { name: 'Add bill' }).first().tap();

	// The name has focus, Split is on for this group, and the bill does not repeat.
	await expect(page.getByLabel('Name')).toBeFocused();
	await expect(page.getByLabel(/Split with/)).toBeChecked();
	await expect(page.getByLabel('Repeat')).toHaveValue('never');
	await page.keyboard.type('Corner Market');
	const amount = page.getByLabel('Amount', { exact: true });
	await expect(amount).toHaveAttribute('inputmode', 'decimal');
	await amount.tap();
	await page.keyboard.type('42.50');
	await page.getByLabel('Already paid').tap();
	await expect(page.getByLabel('Actual amount')).toHaveValue('42.50');
	await page.getByRole('button', { name: 'Save' }).tap();

	await expect(page).toHaveURL(splitsURL(s, month));
	const row = page.getByRole('row', { name: /Corner Market/ }).filter({ visible: true });
	await expect(row).toHaveCount(1);
	await expect(row).toContainText('$42.50');
	await expect(page.getByText('Casey pays Jordan $21.25')).toBeVisible();
});

test('override split for one bill', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Override');
	const month = s.today.slice(0, 7);
	await page.goto(`/add?group=${s.groupId}`);

	await page.getByLabel('Name').fill('Hardware Store');
	await page.getByLabel('Amount', { exact: true }).fill('100');
	await page.getByLabel('Already paid').check();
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
	const bill = (await billsOf(s, page.request, month)).find((b) => b.name === 'Hardware Store');
	expect(bill?.portions).toHaveLength(2);
	expect(bill?.portions).toEqual(
		expect.arrayContaining([
			{ personId: s.jordanId, bp: 2500 },
			{ personId: s.caseyId, bp: 7500 }
		])
	);

	// The bill's page shows the changed split, and its form opens with it.
	await page
		.getByRole('link', { name: /Hardware Store/ })
		.filter({ visible: true })
		.click();
	await expect(page.getByRole('region', { name: 'Split' })).toContainText('Casey 75%');
	await page.getByRole('button', { name: 'Edit split' }).click();
	const popup = page.getByRole('dialog', { name: 'Edit split' });
	await expect(popup.getByLabel('Change split for this bill')).toBeChecked();
	await expect(popup.getByLabel('Casey')).toHaveValue('75');
});

test('record actual and accept new expected amount', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Actual');
	const month = s.today.slice(0, 7);
	await addMonthlyBill(page.request, s, 'Electric', s.jordanId, 18000, month);
	await page.goto(`/splits?group=${s.groupId}&month=${month}`);
	await page
		.getByRole('link', { name: /Electric/ })
		.filter({ visible: true })
		.click();

	const payments = page.getByRole('region', { name: 'Payments' });
	const due = longDay(`${month}-01`);
	await expect(transactionRow(payments, due)).toContainText('$180');
	await rowAction(payments, due, 'Edit');
	await page.getByLabel('Actual amount').fill('212');
	await page.getByLabel('Comment').fill('Rate went up this month');
	await page.getByRole('button', { name: 'Save' }).click();

	const offer = page.getByRole('dialog', {
		name: 'Use $212 as the expected amount from now on?'
	});
	await offer.getByRole('button', { name: 'Use $212' }).click();
	await expect(offer).toBeHidden();
	await expect(transactionRow(payments, due)).toContainText('$212');

	await page.goto(`/splits?group=${s.groupId}&month=${month}`);
	await expect(page.getByText('+$32').filter({ visible: true })).toHaveCount(1);
	await expect(page.getByText('Casey pays Jordan $106')).toBeVisible();

	const list = await ok<Listed[]>(await page.request.get('/api/v1/bills'));
	const electric = (await billsOf(s, page.request, month)).find((b) => b.name === 'Electric');
	expect(list.find((b) => b.id === electric?.billId)?.expectedCents).toBe(21200);
	// The paid due date keeps the amount that was expected of it.
	expect(electric?.expectedCents).toBe(18000);
	expect(electric?.actualCents).toBe(21200);
});

test('a due date in a settled month is read-only', async ({ page, browser }, info) => {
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
	const payments = page.getByRole('region', { name: 'Payments' });
	const due = longDay(`${last}-15`);
	const below = await openRow(payments, due);
	await expect(
		below.getByText(`${monthName(last)} is settled. Reopen it in History to change this due date.`)
	).toBeVisible();
	await expect(transactionRow(payments, due)).toContainText('$100');
	await expect(page.getByText(`${last}-15`, { exact: true })).toHaveCount(0);
	await expect(below.getByRole('button')).toHaveCount(0);
	await expect(page.getByRole('textbox')).toHaveCount(0);
});

test('edit keeps a former member share', async ({ page, browser }, info) => {
	// Riley has a share in last month's bill, then leaves the group while that
	// month is settled. Reopening the month makes the bill editable again.
	const s = await seedGroup(page, browser, info, 'Former');
	const jordan = page.request;
	const riley = await signInOther(browser, 'Riley');
	await ok(
		await jordan.post(`/api/v1/groups/${s.groupId}/members`, {
			headers: origin,
			data: { personId: riley.id }
		})
	);
	const last = monthBefore(s.today);
	const split = [
		{ personId: s.jordanId, bp: 5000 },
		{ personId: s.caseyId, bp: 2500 },
		{ personId: riley.id, bp: 2500 }
	];
	await addBill(jordan, s, 'Cabin rental', s.jordanId, 40000, `${last}-15`, split);
	const view = await ok<{ version: string }>(
		await jordan.get(`/api/v1/groups/${s.groupId}/months/${last}`)
	);
	await ok(
		await jordan.post(`/api/v1/groups/${s.groupId}/months/${last}/settle`, {
			headers: origin,
			data: { version: view.version }
		})
	);
	const removed = await jordan.delete(`/api/v1/groups/${s.groupId}/members/${riley.id}`, {
		headers: origin
	});
	expect(removed.ok(), await removed.text()).toBe(true);
	await ok(
		await jordan.post(`/api/v1/groups/${s.groupId}/months/${last}/reopen`, { headers: origin })
	);

	await page.goto(`/splits?group=${s.groupId}&month=${last}`);
	await page
		.getByRole('link', { name: /Cabin rental/ })
		.filter({ visible: true })
		.click();
	const payments = page.getByRole('region', { name: 'Payments' });
	await rowAction(payments, longDay(`${last}-15`), 'Edit');
	const editor = page.getByRole('group', { name: 'Split for this due date' });
	await expect(editor.getByText('Riley, no longer in the group')).toBeVisible();
	await expect(editor.getByText('Total 100%')).toBeVisible();
	await expect(editor.getByLabel('Casey')).toHaveValue('25');

	await page.getByLabel('Comment').fill('Shared with Riley');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(payments.getByText('Shared with Riley')).toBeVisible();
	const bill = (await billsOf(s, jordan, last)).find((b) => b.name === 'Cabin rental');
	expect(bill?.portions).toHaveLength(3);
	expect(bill?.portions).toEqual(expect.arrayContaining(split));
});

test('a change in a month settled meanwhile is refused', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Late change');
	const last = monthBefore(s.today);
	const { id } = await addBill(page.request, s, 'Groceries', s.jordanId, 10000, `${last}-15`);
	await page.goto(`/bills/${id}`);
	const payments = page.getByRole('region', { name: 'Payments' });
	await rowAction(payments, longDay(`${last}-15`), 'Edit');

	// Casey settles the month while Jordan has the form open.
	const view = await ok<{ version: string }>(
		await s.casey.get(`/api/v1/groups/${s.groupId}/months/${last}`)
	);
	await ok(
		await s.casey.post(`/api/v1/groups/${s.groupId}/months/${last}/settle`, {
			headers: origin,
			data: { version: view.version }
		})
	);

	await page.getByLabel('Actual amount').fill('120');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(payments.getByRole('alert')).toContainText('settled');
	await expect(page.getByLabel('Actual amount')).toHaveValue('120.00');
});

test('change who paid one due date, and remove a skipped one', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'One due date');
	const last = monthBefore(s.today);
	const month = s.today.slice(0, 7);
	const { id } = await addMonthlyBill(page.request, s, 'Lawn care', s.jordanId, 4000, last);
	const gifts = await ok<{ id: number }>(
		await page.request.post(`/api/v1/groups/${s.groupId}/bill-types`, {
			headers: origin,
			data: {
				name: 'Gifts',
				portions: [
					{ personId: s.jordanId, bp: 2000 },
					{ personId: s.caseyId, bp: 8000 }
				]
			}
		})
	);
	await page.goto(`/bills/${id}`);
	const payments = page.getByRole('region', { name: 'Payments' });
	const due = longDay(`${last}-01`);
	await rowAction(payments, due, 'Edit');
	// Another bill type brings its percentages.
	await page.getByLabel('Bill type').selectOption({ label: 'Gifts' });
	const split = page.getByRole('group', { name: 'Split for this due date' });
	await expect(split.getByLabel('Casey')).toHaveValue('80');
	await page.getByLabel('Paid by').selectOption({ label: 'Casey' });
	await page.getByLabel('Actual amount').fill('40');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(transactionRow(payments, due)).toContainText('Paid');
	const paid = (await billsOf(s, page.request, last)).find((b) => b.name === 'Lawn care');
	expect(paid).toMatchObject({ billTypeId: gifts.id, payerId: s.caseyId, actualCents: 4000 });

	// A paid due date stays. An unpaid one can go, with its split.
	const below = await openRow(payments, due);
	await expect(below.getByRole('button', { name: /^Remove/ })).toHaveCount(0);
	const skipped = longDay(`${month}-01`);
	await rowAction(payments, skipped, 'Remove');
	const ask = page.getByRole('dialog', { name: 'Remove this due date?' });
	await expect(ask).toContainText(`leaves Lawn care and ${monthName(month)} in Splits`);
	await ask.getByRole('button', { name: 'Remove' }).click();
	await expect(ask).toBeHidden();
	await expect(transactionRow(payments, skipped)).toHaveCount(0);
	expect(await billsOf(s, page.request, month)).toEqual([]);
});
