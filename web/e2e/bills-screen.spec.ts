import type { APIRequestContext, Page, TestInfo } from '@playwright/test';
import { expect, test } from './fixtures';
import {
	follow,
	hold,
	longDay,
	openRow,
	readyToHold,
	rowAction,
	signIn,
	signInNew,
	transactionRow
} from './helpers';
import { closeSeeds, monthName, ok, origin, ownGroup, seedGroup } from './seed';

// Each test signs in as someone new or makes a group of its own, so no list
// holds another test's bills.
test.afterEach(async ({ page }) => {
	// A test can end while the page still loads an answer that a route changes.
	await page.context().unrouteAll({ behavior: 'ignoreErrors' });
	await page.unrouteAll({ behavior: 'ignoreErrors' });
	await closeSeeds();
});

type Made = { id: number; dues: { scheduledOn: string; dueOn: string; status: string }[] };

function addDays(d: string, days: number): string {
	const t = new Date(`${d}T00:00:00Z`);
	t.setUTCDate(t.getUTCDate() + days);
	return t.toISOString().slice(0, 10);
}

async function todayOf(request: APIRequestContext): Promise<string> {
	return (await ok<{ today: string }>(await request.get('/api/v1/me'))).today;
}

async function addCash(request: APIRequestContext, name: string, on: string) {
	return ok<{ id: number }>(
		await request.post('/api/v1/accounts', {
			headers: origin,
			data: { name, kind: 'checking', startingBalanceCents: 100000, startingOn: on }
		})
	);
}

async function addOwn(
	request: APIRequestContext,
	name: string,
	cents: number,
	firstOn: string,
	repeat = 'monthly'
) {
	const made = await ok<{ id: number }>(
		await request.post('/api/v1/bills', {
			headers: origin,
			data: { name, expectedCents: cents, firstOn, repeat }
		})
	);
	return ok<Made>(await request.get(`/api/v1/bills/${made.id}`));
}

async function addLoan(request: APIRequestContext, name: string, today: string) {
	const loan = await ok<{ id: number }>(
		await request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name,
				kind: 'loan',
				startingBalanceCents: -200000,
				startingOn: addDays(today, -30)
			}
		})
	);
	const details = await request.put(`/api/v1/accounts/${loan.id}/details`, {
		headers: origin,
		data: { dueDay: 15, rateBp: 500, paymentCents: 9000, termMonths: 36 }
	});
	expect(details.ok(), await details.text()).toBe(true);
	return loan;
}

async function menuItem(page: Page, name: string) {
	await page.getByRole('button', { name: 'Bill menu' }).click();
	await page
		.getByRole('dialog', { name: 'Bill menu' })
		.getByRole('button', { name, exact: true })
		.click();
}

function billRow(page: Page, name: string) {
	return page.getByRole('row').filter({ has: page.getByRole('link', { name, exact: true }) });
}

test('add a private monthly bill, change it and stop it', async ({ page }, info) => {
	await signInNew(page, info, 'Bill owner');
	const today = await todayOf(page.request);
	await addCash(page.request, 'Household cash', today);

	// With no bill yet, the list says what one is and how to add it.
	await page.goto('/bills');
	await expect(page.getByText(/^Add what you pay on a schedule/)).toBeVisible();
	await page.getByRole('main').getByRole('link', { name: 'Add bill' }).click();
	await expect(page.getByLabel('Repeat')).toHaveValue('monthly');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByLabel('Name')).toBeFocused();
	await expect(page.getByLabel('Name')).toHaveAttribute('aria-invalid', 'true');
	await page.getByLabel('Name').fill('Phone plan');
	await page.getByLabel('Amount', { exact: true }).fill('65');
	await page.getByLabel('Due date').fill(today);
	await page.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Household cash' });
	await page.getByRole('button', { name: 'Save' }).click();

	await expect(page).toHaveURL(/\/bills\/\d+$/);
	await expect(page.getByRole('heading', { name: 'Phone plan', level: 1 })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Paid from Household cash' })).toBeVisible();

	await page.goto('/bills');
	const row = billRow(page, 'Phone plan');
	await expect(row).toContainText('$65');
	await expect(row).toContainText('Not paid yet');
	// A click beside the name opens the bill too.
	await row.getByRole('cell', { name: '$65' }).click();
	await expect(page).toHaveURL(/\/bills\/\d+$/);

	// Its amount, in the popup of its menu.
	await menuItem(page, 'Edit');
	const popup = page.getByRole('dialog', { name: 'Edit bill' });
	await expect(popup.getByLabel('Name')).toBeFocused();
	await popup.getByLabel('Amount').fill('70');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await expect(page.getByRole('button', { name: 'Bill menu' })).toBeFocused();
	const payments = page.getByRole('region', { name: 'Payments' });
	await expect(transactionRow(payments, longDay(today))).toContainText('$70');

	// One due date alone.
	await rowAction(payments, longDay(today), 'Edit');
	const moved = addDays(today, 2);
	await payments.getByLabel('Due date').fill(moved);
	await payments.getByLabel('Expected amount').fill('82.10');
	await payments.getByRole('button', { name: 'Save' }).click();
	await expect(transactionRow(payments, longDay(moved))).toContainText('$82.10');

	await menuItem(page, 'Edit');
	await expect(popup.getByLabel('Amount')).toHaveValue('70.00');
	await page.keyboard.press('Escape');
	await expect(popup).toBeHidden();

	// Nothing is paid, so the bill can go entirely.
	await menuItem(page, 'Delete');
	const ask = page.getByRole('dialog', { name: 'Delete this bill?' });
	await ask.getByRole('button', { name: 'Delete' }).click();
	await expect(page).toHaveURL(/\/bills$/);
	await expect(page.getByText('Phone plan is deleted.')).toBeVisible();
});

test('stop a bill that has a paid due date', async ({ page }, info) => {
	await signInNew(page, info, 'Bill stopper');
	const today = await todayOf(page.request);
	const bill = await addOwn(page.request, 'Gym', 3000, addDays(today, -3));
	await ok(
		await page.request.patch(`/api/v1/bills/${bill.id}/dues/${bill.dues[0]!.scheduledOn}`, {
			headers: origin,
			data: { actualCents: 3000 }
		})
	);
	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'Stop');
	const ask = page.getByRole('dialog', { name: 'Stop this bill?' });
	await ask.getByRole('button', { name: 'Stop' }).click();
	await expect(ask).toBeHidden();
	await expect(page.getByText(`Stopped ${longDay(today)}`)).toBeVisible();

	await page.goto('/bills');
	await expect(page.getByText('Every bill is paid or stopped.')).toBeVisible();
	await page.getByRole('button', { name: 'Bills menu' }).click();
	await page.getByRole('button', { name: 'Stopped bills' }).click();
	const stopped = page.getByRole('dialog', { name: 'Stopped bills' });
	await expect(billRow(page, 'Gym')).toContainText(longDay(today));
	await stopped.getByRole('link', { name: 'Gym' }).click();
	await expect(page).toHaveURL(new RegExp(`/bills/${bill.id}$`));
});

/** The month a number of months from the one of a date, as "2026-11". */
function monthFrom(date: string, months: number): string {
	const t = new Date(`${date.slice(0, 7)}-01T00:00:00Z`);
	t.setUTCMonth(t.getUTCMonth() + months);
	return t.toISOString().slice(0, 7);
}

test('see what was paid, month by month', async ({ page }, info) => {
	await signInNew(page, info, 'Paid reader');
	const today = await todayOf(page.request);
	const [older, empty, now] = [monthFrom(today, -2), monthFrom(today, -1), monthFrom(today, 0)];
	const add = (name: string, firstOn: string, paid: object) =>
		page.request
			.post('/api/v1/bills', {
				headers: origin,
				data: { name, expectedCents: 7000, firstOn, repeat: 'never' }
			})
			.then((r) => ok<{ id: number }>(r))
			.then((b) =>
				page.request.patch(`/api/v1/bills/${b.id}/dues/${firstOn}`, { headers: origin, data: paid })
			)
			.then((r) => ok(r));
	await add('Chimney', `${older}-20`, { handled: true });
	await add('Dentist', `${older}-05`, { actualCents: 9450 });
	const label = (m: string) => `${monthName(m)} ${m.slice(0, 4)}`;

	await page.goto('/bills');
	await expect(page.getByText('Every bill is paid or stopped.')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Bills menu' })).toHaveCount(0);
	await page.getByRole('link', { name: 'Paid', exact: true }).click();
	await expect(page.getByText(`No paid bills in ${label(now)}.`)).toBeVisible();
	const months = page.getByRole('navigation', { name: 'Month' });
	await expect(months.getByRole('link', { name: /^Later/ })).toHaveCount(0);

	await months.getByRole('link', { name: `Earlier month, ${label(empty)}` }).click();
	await expect(page.getByText(`No paid bills in ${label(empty)}.`)).toBeVisible();
	await expect(months.getByRole('link', { name: /^Earlier/ })).toBeFocused();
	await months.getByRole('link', { name: `Earlier month, ${label(older)}` }).click();
	await expect(months.getByRole('link', { name: /^Earlier/ })).toHaveCount(0);
	await expect(months.getByRole('link', { name: 'Nothing earlier' })).toBeFocused();
	await expect(billRow(page, 'Chimney')).toContainText('Paid another way');
	await expect(billRow(page, 'Chimney')).toContainText('$70');
	await expect(billRow(page, 'Dentist')).toContainText('$94.50');
	const total = page.getByRole('listitem').filter({ hasText: 'Bills paid' });
	await expect(total).toContainText('$164.50');
	await expect(page.getByText('Card payments')).toHaveCount(0);

	// A reload and Back keep the month.
	await page.reload();
	await expect(total).toContainText('$164.50');
	await billRow(page, 'Dentist').getByRole('cell', { name: '$94.50' }).click();
	await expect(page).toHaveURL(new RegExp(`/bills/\\d+\\?due=${older}-05$`));
	await page.goBack();
	await expect(total).toContainText('$164.50');

	// An address with a month from before those it has opens this month.
	await page.goto('/bills?view=paid&month=2020-01');
	await expect(page.getByText(`No paid bills in ${label(now)}.`)).toBeVisible();
	await expect(page).toHaveURL(/view=paid$/);
});

test('an older bill is in the menu, and a card payment for no due date in Paid', async ({
	page
}, info) => {
	await signInNew(page, info, 'Older reader');
	const today = await todayOf(page.request);
	const long = `${monthFrom(today, -20)}-12`;
	const roof = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name: 'Roof repair',
				expectedCents: 7000,
				firstOn: long,
				repeat: 'never',
				actualCents: 7000
			}
		})
	);
	const cash = await addCash(page.request, 'Household cash', addDays(today, -5));
	const card = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Store card',
				kind: 'card',
				startingBalanceCents: -30000,
				startingOn: addDays(today, -5)
			}
		})
	);
	// The payments are from before the days that count toward the next due date.
	const dueDay = Number(addDays(today, -3).slice(8));
	const saved = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay, rateBp: 2000, minPaymentCents: 2500 }
	});
	expect(saved.ok(), await saved.text()).toBe(true);
	for (const cents of [4000, 2500]) {
		const spent = await ok<{ id: number }>(
			await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
				headers: origin,
				data: { postedOn: addDays(today, -5), amountCents: -cents, description: 'STORE CARD' }
			})
		);
		const linked = await page.request.post(`/api/v1/transactions/${spent.id}/links`, {
			headers: origin,
			data: { kind: 'payment', targetAccountId: card.id }
		});
		expect(linked.ok(), await linked.text()).toBe(true);
	}

	await page.goto('/bills');
	await expect(billRow(page, 'Roof repair')).toHaveCount(0);
	await page.getByRole('button', { name: 'Bills menu' }).click();
	await expect(page.getByRole('button', { name: 'Stopped bills' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Older bills' }).click();
	await expect(billRow(page, 'Roof repair')).toContainText(longDay(long));
	await billRow(page, 'Roof repair').getByRole('link').click();
	await expect(page).toHaveURL(new RegExp(`/bills/${roof.id}$`));

	const on = addDays(today, -5);
	await page.goto(`/bills?view=paid&month=${on.slice(0, 7)}`);
	const total = page.getByRole('listitem').filter({ hasText: 'Card payments' });
	await expect(total).toContainText('$65');
	const second = billRow(page, 'Store card').filter({ hasText: '$25' });
	await expect(second).toContainText('Paid on this day');
	await second.getByRole('link').click();
	await expect(page).toHaveURL(new RegExp(`due=${on}&payment=2$`));
	const details = page.getByRole('button', { name: /^Details for .*, payment 2$/ });
	await expect(details).toHaveAttribute('aria-expanded', 'true');
	await expect(details).toBeFocused();
});

test('a late answer for another month is dropped', async ({ page }, info) => {
	await signInNew(page, info, 'Paid racer');
	const today = await todayOf(page.request);
	const older = monthFrom(today, -1);
	const bill = await addOwn(page.request, 'Water', 4000, `${older}-10`);
	await ok(
		await page.request.patch(`/api/v1/bills/${bill.id}/dues/${older}-10`, {
			headers: origin,
			data: { actualCents: 4100 }
		})
	);
	await page.goto('/bills?view=paid');
	const months = page.getByRole('navigation', { name: 'Month' });
	await expect(months.getByRole('link', { name: /^Earlier/ })).toBeVisible();
	let release = () => {};
	const held = new Promise<void>((done) => (release = done));
	await page.context().route(`**/api/v1/bills/paid?month=${older}`, async (route) => {
		const response = await route.fetch();
		await held;
		await route.fulfill({ response });
	});
	const late = page.waitForRequest(`**/api/v1/bills/paid?month=${older}`);
	await months.getByRole('link', { name: /^Earlier/ }).click();
	const request = await late;
	await page.goBack();
	const empty = page.getByText(/^No paid bills in /);
	await expect(empty).toBeVisible();
	release();
	await request.response();
	await expect(billRow(page, 'Water')).toHaveCount(0);
	await expect(empty).toBeVisible();
});

test('mark a due date Paid another way and take it back', async ({ page }, info) => {
	await signInNew(page, info, 'Bill marker');
	const today = await todayOf(page.request);
	const due = addDays(today, -2);
	const bill = await addOwn(page.request, 'Lawn care', 4000, due);
	await page.goto('/bills');
	await expect(billRow(page, 'Lawn care')).toContainText('Overdue');
	await page.goto(`/bills/${bill.id}`);

	// The prompt opens the due date it is about.
	await page.getByRole('button', { name: 'Review' }).click();
	const payments = page.getByRole('region', { name: 'Payments' });
	const button = payments.getByRole('button', { name: `Details for ${longDay(due)}` });
	await expect(button).toHaveAttribute('aria-expanded', 'true');
	await expect(button).toBeFocused();
	await rowAction(payments, longDay(due), 'Paid another way');
	await expect(transactionRow(payments, longDay(due))).toContainText('Paid another way');
	await expect(page.getByText(/is overdue\.$/)).toHaveCount(0);
	await rowAction(payments, longDay(due), 'Undo Paid another way');
	await expect(transactionRow(payments, longDay(due))).toContainText('Overdue');
});

test('split a bill, then end the split', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Bill split');
	// With a second group the form asks which one.
	await ok(
		await page.request.post('/api/v1/groups', {
			headers: origin,
			data: { name: `Other ${s.name}` }
		})
	);
	const name = `Water ${s.name}`;
	const bill = await addOwn(page.request, name, 6000, s.today);
	await ok(
		await page.request.patch(`/api/v1/bills/${bill.id}/dues/${s.today}`, {
			headers: origin,
			data: { comment: 'Leak in the garden' }
		})
	);
	await page.goto(`/bills/${bill.id}`);
	await page.getByRole('button', { name: 'Split this bill' }).click();
	const popup = page.getByRole('dialog', { name: 'Split this bill' });
	await expect(popup.getByLabel('First due date to split')).toHaveAccessibleDescription(
		`The group will see the comment on ${longDay(s.today)}.`
	);
	await popup.getByLabel('Group', { exact: true }).selectOption({ label: s.name });
	await popup.getByLabel('Paid by').selectOption({ label: 'Jordan' });
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	const split = page.getByRole('region', { name: 'Split' });
	await expect(split).toContainText(s.name);
	await expect(split).toContainText('Jordan 50%');

	// The entry is in the group's month, and opens the bill.
	const month = s.today.slice(0, 7);
	await page.goto(`/splits?group=${s.groupId}&month=${month}`);
	await page.getByRole('link', { name }).filter({ visible: true }).click();
	await expect(page).toHaveURL(new RegExp(`/bills/${bill.id}\\?due=${s.today}$`));

	// Casey sees it in the list too.
	const seen = await ok<{ id: number }[]>(await s.casey.get('/api/v1/bills'));
	expect(seen.some((b) => b.id === bill.id)).toBe(true);

	await page.getByRole('button', { name: 'End split' }).click();
	const ask = page.getByRole('dialog', { name: 'End this split?' });
	await ask.getByRole('button', { name: 'End split' }).click();
	await expect(page.getByRole('button', { name: 'Split this bill' })).toBeVisible();
	await expect(split).toHaveCount(0);
	const below = await openRow(page.getByRole('region', { name: 'Payments' }), longDay(s.today));
	await expect(below.getByText('Counts in')).toHaveCount(0);
	await page.goto(`/splits?group=${s.groupId}&month=${month}`);
	await expect(page.getByText(`Nobody owes anything for ${monthName(month)}.`)).toBeVisible();
	await page.goto('/bills');
	await expect(billRow(page, name)).toHaveCount(1);
});

test('a bill of the 31st keeps its day for a member who first sees it in a shorter month', async ({
	page,
	browser
}, info) => {
	const s = await seedGroup(page, browser, info, 'Bill day');
	// The last day of the last month before this one without a 31st, and the 31st before it.
	const dayBefore = (month: string) => addDays(`${month.slice(0, 7)}-01`, -1);
	let end = dayBefore(s.today);
	while (end.endsWith('31')) end = dayBefore(end);
	const first = dayBefore(end);
	const name = `Parking ${s.name}`;
	const bill = await addOwn(page.request, name, 9000, first);
	await ok(
		await page.request.put(`/api/v1/bills/${bill.id}/split`, {
			headers: origin,
			data: { groupId: s.groupId, billTypeId: s.billTypeId, payerId: s.jordanId, fromOn: end }
		})
	);

	const context = await browser.newContext();
	const casey = await context.newPage();
	await signIn(casey, 'Casey');
	await casey.goto(`/bills/${bill.id}`);
	await expect(casey.getByText('Monthly on the 31st')).toBeVisible();
	const edit = casey.getByRole('dialog', { name: 'Edit bill' });
	/** Changes the repeat alone, and returns the due date the form shows. */
	const repeat = async (label: string) => {
		await menuItem(casey, 'Edit');
		const on = await edit.getByLabel('Due date').inputValue();
		await edit.getByLabel('Repeat').selectOption({ label });
		await edit.getByRole('button', { name: 'Save' }).click();
		await expect(edit).toBeHidden();
		return on;
	};
	const next = await repeat('Yearly');
	await expect(
		casey.getByText(`Yearly on ${monthName(next.slice(0, 7))} ${Number(next.slice(8))}`)
	).toBeVisible();
	await repeat('Monthly');
	await expect(casey.getByText('Monthly on the 31st')).toBeVisible();
	const payments = casey.getByRole('region', { name: 'Payments' });
	await expect(transactionRow(payments, longDay(end))).toHaveCount(1);
	await context.close();
});

test('auto-confirm turns on from the menu of a split bill', async ({ page }, info) => {
	// Someone new, so the streak and the account stay out of the other tests.
	const name = await signInNew(page, info, 'Bill auto');
	const me = await ok<{ person: { id: number }; today: string }>(
		await page.request.get('/api/v1/me')
	);
	const post = async (path: string, data: object) =>
		ok<{ id: number }>(await page.request.post(path, { headers: origin, data }));
	const group = await post('/api/v1/groups', { name });
	const type = await post(`/api/v1/groups/${group.id}/bill-types`, {
		name: 'Power',
		portions: [{ personId: me.person.id, bp: 10000 }]
	});
	const cash = await addCash(page.request, 'Auto cash', addDays(me.today, -120));
	const bill = await addOwn(page.request, 'City Power', 6000, addDays(me.today, -75));
	await ok(
		await page.request.put(`/api/v1/bills/${bill.id}/split`, {
			headers: origin,
			data: {
				groupId: group.id,
				billTypeId: type.id,
				payerId: me.person.id,
				fromOn: bill.dues[0]!.scheduledOn
			}
		})
	);
	// Three accepted suggestions in a row offer the switch.
	for (const d of bill.dues.slice(0, 3)) {
		const t = await ok<{ id: number }>(
			await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
				headers: origin,
				data: { postedOn: d.dueOn, amountCents: -6000, description: 'CITY POWER' }
			})
		);
		const list = await ok<{ id: number; transactionId: number; billId?: number }[]>(
			await page.request.get('/api/v1/suggestions')
		);
		const wanted = list.find((x) => x.transactionId === t.id && x.billId === bill.id);
		expect(wanted, `no suggestion for ${d.dueOn}`).toBeTruthy();
		const done = await page.request.post(`/api/v1/suggestions/${wanted!.id}/accept`, {
			headers: origin
		});
		expect(done.status(), await done.text()).toBe(204);
	}

	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'Auto-confirm');
	const popup = page.getByRole('dialog', { name: 'Auto-confirm' });
	await popup.getByRole('button', { name: 'Turn on' }).click();
	await expect(popup.getByText(/^On\./)).toBeVisible();

	// Opened again, it shows what was chosen.
	await page.keyboard.press('Escape');
	await menuItem(page, 'Auto-confirm');
	await expect(popup.getByText(/^On\./)).toBeVisible();
	await popup.getByRole('button', { name: 'Turn off' }).click();
	await expect(popup.getByText(/^Off\./)).toBeVisible();
	await page.keyboard.press('Escape');
	await menuItem(page, 'Auto-confirm');
	await expect(popup.getByText(/^Off\./)).toBeVisible();
});

test('someone with no accounts adds a paid split bill in one form', async ({
	page,
	browser
}, info) => {
	const s = await seedGroup(page, browser, info, 'No accounts');
	const other = await browser.newContext();
	try {
		const p = await other.newPage();
		await signInNew(p, info, 'Bill newcomer');
		await p.goto('/bills');
		await expect(p.getByText(/^Add a bill you share with others/)).toBeVisible();
		await expect(p.getByRole('link', { name: 'Create a group' })).toBeVisible();

		const me = await ok<{ person: { id: number } }>(await p.request.get('/api/v1/me'));
		await ok(
			await page.request.post(`/api/v1/groups/${s.groupId}/members`, {
				headers: origin,
				data: { personId: me.person.id }
			})
		);
		await p.reload();
		await p.getByRole('main').getByRole('link', { name: 'Add bill' }).click();
		await expect(p.getByLabel(/Split with/)).toBeChecked();
		await expect(p.getByLabel('Paid from', { exact: true })).toHaveCount(0);
		await p.getByLabel('Name').fill('Farmers market');
		await p.getByLabel('Amount', { exact: true }).fill('42.50');
		await p.getByLabel('Already paid').check();
		await p.getByRole('button', { name: 'Save' }).click();
		await expect(p).toHaveURL(/\/bills\/\d+$/);
		const payments = p.getByRole('region', { name: 'Payments' });
		await expect(transactionRow(payments, longDay(s.today))).toContainText('$42.50');
		await expect(transactionRow(payments, longDay(s.today))).toContainText('Paid');
	} finally {
		await other.close();
	}
});

test('a bill that is a loan payment goes on as the loan', async ({ page }, info) => {
	await signInNew(page, info, 'Bill to loan');
	const today = await todayOf(page.request);
	await addLoan(page.request, 'Bike loan', today);
	const bill = await addOwn(page.request, 'Bike payment', 9000, today);

	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'This is a loan payment');
	const popup = page.getByRole('dialog', { name: 'This is a loan payment' });
	await popup.getByLabel('Account').selectOption({ label: 'Bike loan' });
	await popup.getByRole('button', { name: 'Continue' }).click();
	const ask = page.getByRole('dialog', { name: 'Use Bike loan instead?' });
	await ask.getByRole('button', { name: 'Use the account' }).click();
	await expect(page.getByRole('heading', { name: 'Bike loan', level: 1 })).toBeVisible();
	expect(page.url()).not.toMatch(new RegExp(`/bills/${bill.id}$`));
});

test('Bills and Splits are tabs on a phone', async ({ page }, info) => {
	test.skip(!info.project.name.startsWith('phone'), 'the sidebar has a link to each');
	await signInNew(page, info, 'Bill tabs');
	await page.goto('/bills');
	const tabs = page.getByRole('navigation', { name: 'Bills and splits' });
	const bar = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Bills' });
	await expect(bar).toHaveAttribute('aria-current', 'page');
	const box = await tabs.getByRole('link', { name: 'Splits' }).boundingBox();
	expect(box!.height).toBeGreaterThanOrEqual(44);
	await tabs.getByRole('link', { name: 'Splits' }).tap();
	await expect(page).toHaveURL(/\/splits/);
	await expect(bar).toHaveAttribute('aria-current', 'page');
	await tabs.getByRole('link', { name: 'Bills' }).tap();
	await expect(page).toHaveURL(/\/bills$/);
});

test('the first split of a loan says what the group will see', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Loan split');
	const other = await browser.newContext();
	try {
		// Someone new owns the loan: an account of Jordan's would show in other tests.
		const p = await other.newPage();
		await signInNew(p, info, 'Loan owner');
		const me = await ok<{ person: { id: number } }>(await p.request.get('/api/v1/me'));
		await ok(
			await page.request.post(`/api/v1/groups/${s.groupId}/members`, {
				headers: origin,
				data: { personId: me.person.id }
			})
		);
		const loan = await addLoan(p.request, 'Van loan', s.today);
		const mine = await ok<{ id: number; accountId?: number }[]>(
			await p.request.get('/api/v1/bills')
		);
		const bill = mine.find((b) => b.accountId === loan.id)!;
		await p.goto(`/bills/${bill.id}`);
		await p.getByRole('button', { name: 'Split this bill' }).click();
		const popup = p.getByRole('dialog', { name: 'Split this bill' });
		await popup.getByRole('button', { name: 'Save' }).click();
		const ask = p.getByRole('dialog', { name: 'Split Van loan?' });
		await expect(
			ask.getByText(
				"The group will see this payment's name, date and amount. It will not see the balance or the rate."
			)
		).toBeVisible();
		await ask.getByRole('button', { name: 'Split', exact: true }).click();
		await expect(p.getByRole('region', { name: 'Split' })).toContainText(s.name);

		// The payer picks the account it is paid from. The loan sets the rest.
		await addCash(p.request, 'Van cash', s.today);
		await p.reload();
		await menuItem(p, 'Paid from');
		const from = p.getByRole('dialog', { name: 'Paid from' });
		await from.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Van cash' });
		await from.getByRole('button', { name: 'Save' }).click();
		await expect(from).toBeHidden();
		await expect(p.getByRole('link', { name: 'Paid from Van cash' })).toBeVisible();

		// Jordan sees the payment, with no way into the account.
		await page.goto(`/bills/${bill.id}`);
		await expect(page.getByRole('heading', { name: 'Van loan', level: 1 })).toBeVisible();
		await expect(page.getByRole('link', { name: 'Van loan details' })).toHaveCount(0);

		// Jordan ends the split, and with it their own sight of the bill.
		await page.getByRole('button', { name: 'End split' }).click();
		await page
			.getByRole('dialog', { name: 'End this split?' })
			.getByRole('button', { name: 'End split' })
			.click();
		await expect(page).toHaveURL(/\/bills$/);
		await expect(
			page.getByText('Van loan is not split any more. You no longer see it.')
		).toBeVisible();
	} finally {
		await other.close();
	}
});

test('a stale edit takes the new values and keeps what was typed', async ({ page }, info) => {
	await signInNew(page, info, 'Bill stale');
	const today = await todayOf(page.request);
	const bill = await addOwn(page.request, 'Internet', 5000, today);
	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'Edit');
	const popup = page.getByRole('dialog', { name: 'Edit bill' });
	await popup.getByLabel('Name').fill('Internet at home');

	// The amount changes elsewhere meanwhile.
	const now = await ok<{ revision: number }>(await page.request.get(`/api/v1/bills/${bill.id}`));
	await ok(
		await page.request.put(`/api/v1/bills/${bill.id}`, {
			headers: origin,
			data: {
				name: 'Internet',
				expectedCents: 5500,
				firstOn: today,
				repeat: 'monthly',
				revision: now.revision
			}
		})
	);
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup.getByRole('alert')).toHaveText('This bill changed. Check it and save again.');
	await expect(popup.getByLabel('Name')).toHaveValue('Internet at home');
	await expect(popup.getByLabel('Amount')).toHaveValue('55.00');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await expect(page.getByRole('heading', { name: 'Internet at home', level: 1 })).toBeVisible();
});

test('unlinking a split transaction asks when a comment goes with it', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Bill unlink');
	const me = await ok<{ person: { id: number }; today: string }>(
		await page.request.get('/api/v1/me')
	);
	const post = async (path: string, data: object) =>
		ok<{ id: number }>(await page.request.post(path, { headers: origin, data }));
	const group = await post('/api/v1/groups', { name });
	await post(`/api/v1/groups/${group.id}/bill-types`, {
		name: 'Groceries',
		portions: [{ personId: me.person.id, bp: 10000 }]
	});
	const cash = await addCash(page.request, 'Unlink cash', addDays(me.today, -30));
	await post(`/api/v1/accounts/${cash.id}/entries`, {
		postedOn: me.today,
		amountCents: -2500,
		description: 'CORNER SHOP'
	});
	await page.goto(`/accounts/${cash.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	await transactionRow(list, 'CORNER SHOP')
		.getByRole('button', { name: /^Split/ })
		.click();
	const popup = page.getByRole('dialog', { name: /^Split/ });
	await popup.getByLabel('Comment').fill('For the picnic');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();

	const below = await openRow(list, 'CORNER SHOP');
	await below.getByRole('button', { name: /^Unlink/ }).click();
	const ask = page.getByRole('dialog', { name: 'Unlink this transaction?' });
	await expect(ask).toContainText('Its split is deleted, with its comment.');
	await ask.getByRole('button', { name: 'Unlink' }).click();
	await expect(ask).toBeHidden();
	await expect(below.getByRole('button', { name: /^Unlink/ })).toHaveCount(0);
});

test.beforeEach(({ context }) => readyToHold(context));

test('every panel of a bill opens a second time', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Bill panels');
	const today = await todayOf(page.request);
	await ownGroup(page.request, name);
	await addLoan(page.request, 'Boat loan', today);
	const bill = await addOwn(page.request, 'Boat payment', 9000, today);
	await page.goto(`/bills/${bill.id}`);

	const twice = async (open: () => Promise<void>, title: string, shows: string) => {
		const popup = page.getByRole('dialog', { name: title, exact: true });
		for (let i = 0; i < 2; i++) {
			await open();
			await expect(popup.getByLabel(shows, { exact: true })).toBeVisible();
			await popup.getByRole('button', { name: 'Cancel' }).click();
			await expect(popup).toBeHidden();
		}
	};
	const press = (label: string) => () => page.getByRole('button', { name: label }).click();
	await twice(press('Split this bill'), 'Split this bill', 'Bill type');
	await twice(() => menuItem(page, 'Edit'), 'Edit bill', 'Name');
	await twice(() => menuItem(page, 'This is a loan payment'), 'This is a loan payment', 'Account');

	await press('Split this bill')();
	const popup = page.getByRole('dialog', { name: 'Split this bill' });
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await twice(press('Edit split'), 'Edit split', 'Bill type');

	for (let i = 0; i < 2; i++) {
		await menuItem(page, 'History');
		const history = page.getByRole('dialog', { name: 'Bill History' });
		await expect(history.getByText('Added', { exact: true })).toBeVisible();
		await page.keyboard.press('Escape');
		await expect(history).toBeHidden();
	}
});

test('Add bill says what a split still needs, and saves without one', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Bill no group');
	const today = await todayOf(page.request);
	await addCash(page.request, 'Everyday', today);
	const fill = async (bill: string) => {
		await page.goto('/add');
		await page.getByLabel('Name').fill(bill);
		await page.getByLabel('Amount', { exact: true }).fill('12');
	};
	const split = page.getByLabel(/Split with/);
	const save = page.getByRole('button', { name: 'Save' });

	await fill('No group yet');
	await split.check();
	await save.click();
	const alert = page.getByRole('main').getByRole('alert');
	await expect(alert).toHaveText('Create a group first, or turn off Split.');
	await expect(alert).toBeFocused();
	await expect(page.getByRole('link', { name: 'Create a group' })).toBeVisible();
	await split.uncheck();
	await save.click();
	await expect(page.getByRole('heading', { name: 'No group yet', level: 1 })).toBeVisible();

	await ownGroup(page.request, name, false);
	await fill('No bill type yet');
	await split.check();
	await expect(page.getByText(/has no bill types yet/)).toBeVisible();
	await save.click();
	await expect(alert).toHaveText('Add a bill type in Group settings first, or turn off Split.');
	await expect(page.getByRole('link', { name: 'Group settings' })).toBeVisible();

	// A group that does not load says so on Save too.
	await page
		.context()
		.route('**/api/v1/groups/*/bill-types', (route) =>
			route.fulfill({ status: 500, json: { status: 500, title: 'Internal Server Error' } })
		);
	await fill('Group does not load');
	await split.check();
	await expect(page.getByText('This group could not be loaded.')).toBeVisible();
	await save.click();
	await expect(
		page.getByText('The group is not loaded. Try again, or turn off Split.')
	).toBeFocused();
});

test('someone with no accounts and no group can add a bill of their own', async ({
	page
}, info) => {
	await signInNew(page, info, 'Bill alone');
	await page.goto('/bills');
	await page.getByRole('main').getByRole('link', { name: 'Add bill' }).click();
	await expect(page.getByLabel(/Split with/)).not.toBeChecked();
	await page.getByLabel('Name').fill('Library card');
	await page.getByLabel('Amount', { exact: true }).fill('5');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('heading', { name: 'Library card', level: 1 })).toBeVisible();
});

test('a bill in another currency never shows dollars', async ({ page }, info) => {
	await signInNew(page, info, 'Bill euros');
	const today = await todayOf(page.request);
	const cash = await addCash(page.request, 'Lisbon cash', today);
	const bill = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name: 'Lisbon rent',
				expectedCents: 50000,
				firstOn: today,
				repeat: 'monthly',
				paidFromAccountId: cash.id
			}
		})
	);
	const made = await ok<{ revision: number }>(await page.request.get(`/api/v1/bills/${bill.id}`));
	await ok(
		await page.request.put(`/api/v1/bills/${bill.id}`, {
			headers: origin,
			data: {
				name: 'Lisbon rent',
				expectedCents: 51000,
				firstOn: today,
				repeat: 'monthly',
				paidFromAccountId: cash.id,
				revision: made.revision
			}
		})
	);
	// The bank sets an account's currency, so the answers are changed here.
	const amounts = /\/api\/v1\/((bills|accounts)(\/\d+)?$|bills\/\d+\/(dues\/|history\b)|history\b)/;
	await page.context().route(amounts, async (route) => {
		if (!['GET', 'PATCH'].includes(route.request().method())) return route.fallback();
		const response = await route.fetch();
		const text = (await response.text()).replaceAll('"currency":"USD"', '"currency":"EUR"');
		await route.fulfill({ response, body: text });
	});

	await page.goto(`/bills/${bill.id}`);
	const main = page.getByRole('main');
	await expect(main.getByText('510 EUR').first()).toBeVisible();
	await expect(main).not.toContainText('$', { useInnerText: true });
	await rowAction(page.getByRole('region', { name: 'Payments' }), longDay(today), 'Edit');
	await expect(main.getByLabel('Expected amount')).toBeVisible();
	await expect(main).not.toContainText('$', { useInnerText: true });
	await main.getByLabel('Actual amount').fill('495');
	await main.getByRole('button', { name: 'Save' }).click();
	const offer = page.getByRole('dialog', { name: /as the expected amount/ });
	await expect(offer).toContainText('495 EUR');
	await expect(offer).not.toContainText('$', { useInnerText: true });
	await offer.getByRole('button', { name: 'Cancel' }).click();

	await menuItem(page, 'History');
	const history = page.getByRole('dialog', { name: 'Bill History' });
	await expect(history).toContainText('510 EUR');
	await expect(history).not.toContainText('$', { useInnerText: true });
	await page.keyboard.press('Escape');
	await menuItem(page, 'Edit');
	const edit = page.getByRole('dialog', { name: 'Edit bill' });
	await expect(edit.getByLabel('Amount')).toHaveValue('510.00');
	await expect(edit).toContainText('EUR');
	await expect(edit).not.toContainText('$', { useInnerText: true });

	// A new bill takes the currency of the account that pays it.
	await page.goto('/add');
	await expect(main).toContainText('$', { useInnerText: true });
	await page.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Lisbon cash' });
	await expect(main).toContainText('EUR', { useInnerText: true });
	await expect(main).not.toContainText('$', { useInnerText: true });
	// Groups count in US dollars.
	await expect(main.getByRole('checkbox', { name: /^Split with/ })).toBeDisabled();
	await expect(main.getByText('Only a bill in US dollars can be split.')).toBeVisible();
	await page.getByLabel('Paid from', { exact: true }).selectOption({ index: 0 });
	await expect(main.getByRole('checkbox', { name: /^Split with/ })).toBeEnabled();

	// The totals name what they leave out, and the full History has no dollars either.
	// It does not repeat: on the first of a month, a monthly one would be due twice in it.
	await addOwn(page.request, 'Lisbon water', 9000, addDays(today, -1), 'never');
	await page.goto('/bills');
	const left = main.getByRole('listitem').filter({ hasText: 'Left to pay this month' });
	await expect(left).toContainText('$0');
	await expect(left).toContainText('Plus 90 EUR');
	const late = main
		.getByRole('listitem')
		.filter({ has: page.getByText('Overdue', { exact: true }) });
	await expect(late).toContainText('Plus 90 EUR');
	await page.goto('/history');
	const change = main.getByRole('listitem').filter({ hasText: 'Lisbon rent' });
	await expect(change.first()).toContainText('EUR');
	await expect(change.first()).not.toContainText('$', { useInnerText: true });
});

test('a late answer for one bill leaves the next one alone', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Bill late');
	const today = await todayOf(page.request);
	await ownGroup(page.request, name);
	const first = await addOwn(page.request, 'First bill', 1000, today);
	const second = await addOwn(page.request, 'Second bill', 2000, today);
	const third = await addOwn(page.request, 'Third bill', 3000, today);

	// A split is saved while the next bill's own split form opens.
	await page.goto(`/bills/${first.id}`);
	const popup = page.getByRole('dialog', { name: 'Split this bill' });
	await page.getByRole('button', { name: 'Split this bill' }).click();
	const split = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${first.id}/split$`));
	await popup.getByRole('button', { name: 'Save' }).click();
	await split.answered;
	await follow(page, `/bills/${second.id}`);
	await expect(page.getByRole('heading', { name: 'Second bill', level: 1 })).toBeVisible();
	await page.getByRole('button', { name: 'Split this bill' }).click();
	await expect(popup.getByLabel('Bill type')).toBeVisible();
	await expect(popup.getByRole('button', { name: 'Save' })).toBeEnabled();
	await split.release();
	await page.waitForTimeout(500);
	await expect(popup.getByLabel('Bill type')).toBeVisible();
	await popup.getByRole('button', { name: 'Cancel' }).click();

	// A typed amount of one bill is not offered for another.
	await rowAction(page.getByRole('region', { name: 'Payments' }), longDay(today), 'Edit');
	await page.getByLabel('Actual amount').fill('21');
	const due = await hold(page, 'PATCH', new RegExp(`/api/v1/bills/${second.id}/dues/`));
	await page.getByRole('main').getByRole('button', { name: 'Save' }).click();
	await due.answered;
	await follow(page, `/bills/${third.id}`);
	await expect(page.getByRole('heading', { name: 'Third bill', level: 1 })).toBeVisible();
	await due.release();
	await page.waitForTimeout(500);
	await expect(page.getByRole('dialog', { name: /as the expected amount/ })).toHaveCount(0);

	// Nor does a delete that is done pull the person off the bill they are on.
	const gone = await addOwn(page.request, 'Last bill', 4000, today);
	await page.goto(`/bills/${gone.id}`);
	await menuItem(page, 'Delete');
	const removed = await hold(page, 'DELETE', new RegExp(`/api/v1/bills/${gone.id}$`));
	await page
		.getByRole('dialog', { name: 'Delete this bill?' })
		.getByRole('button', { name: 'Delete' })
		.click();
	await removed.answered;
	await follow(page, `/bills/${third.id}`);
	await expect(page.getByRole('heading', { name: 'Third bill', level: 1 })).toBeVisible();
	await removed.release();
	await page.waitForTimeout(500);
	await expect(page).toHaveURL(new RegExp(`/bills/${third.id}$`));
});

/**
 * Two bills of someone new, Alpha of their own and Beta split, with the page on Alpha after
 * Beta.
 */
async function twoBills(page: Page, info: TestInfo, base: string) {
	const name = await signInNew(page, info, base);
	const today = await todayOf(page.request);
	const group = await ownGroup(page.request, name);
	const alpha = await addOwn(page.request, 'Alpha bill', 1000, today);
	const beta = await addOwn(page.request, 'Beta bill', 2000, today);
	const types = await ok<{ id: number }[]>(
		await page.request.get(`/api/v1/groups/${group.id}/bill-types`)
	);
	const me = await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me'));
	await ok(
		await page.request.put(`/api/v1/bills/${beta.id}/split`, {
			headers: origin,
			data: {
				groupId: group.id,
				billTypeId: types[0]!.id,
				payerId: me.person.id,
				fromOn: today
			}
		})
	);
	const heading = (text: string) => page.getByRole('heading', { name: text, level: 1 });
	const toBeta = async () => {
		await follow(page, `/bills/${beta.id}`);
		await expect(heading('Beta bill')).toBeVisible();
	};
	await page.goto(`/bills/${beta.id}`);
	await expect(heading('Beta bill')).toBeVisible();
	await follow(page, `/bills/${alpha.id}`);
	await expect(heading('Alpha bill')).toBeVisible();
	const editing = page.getByRole('dialog', { name: 'Edit bill' });
	return {
		alpha,
		beta,
		alphaTitle: heading('Alpha bill'),
		betaTitle: heading('Beta bill'),
		toBeta,
		editing,
		splitting: page.getByRole('dialog', { name: 'Split this bill' }),
		payments: page.getByRole('region', { name: 'Payments' }),
		openSplit: () => page.getByRole('button', { name: 'Split this bill' }).click(),
		/** Saves a new amount of Alpha, and holds the answer. */
		async saveSlowly(amount: string) {
			await menuItem(page, 'Edit');
			await editing.getByLabel('Amount').fill(amount);
			const saved = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${alpha.id}$`));
			await editing.getByRole('button', { name: 'Save' }).click();
			await saved.answered;
			return saved;
		}
	};
}

test('a save that ends while its bill loads again leaves the bill showing', async ({
	page
}, info) => {
	const t = await twoBills(page, info, 'Bill visits');
	const saved = await t.saveSlowly('11');
	await page.goBack();
	await expect(t.betaTitle).toBeVisible();
	const again = await hold(page, 'GET', new RegExp(`/api/v1/bills/${t.alpha.id}$`));
	await page.goForward();
	await again.answered;
	await saved.release();
	await page.waitForTimeout(500);
	await again.release();
	await expect(t.alphaTitle).toBeVisible();
	await expect(t.payments).toContainText('$11');
});

test('a late save leaves a form of a later visit open', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill returns');
	const saved = await t.saveSlowly('12');
	await t.toBeta();
	await page.goBack();
	await expect(t.alphaTitle).toBeVisible();
	await t.openSplit();
	await expect(t.splitting.getByLabel('Bill type')).toBeVisible();
	await saved.release();
	await page.waitForTimeout(500);
	await expect(t.splitting.getByLabel('Bill type')).toBeVisible();
});

test('a late save leaves a form opened after its own open', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill forms');
	const saved = await t.saveSlowly('13');
	await page.keyboard.press('Escape');
	await expect(t.editing).toBeHidden();
	await t.openSplit();
	await expect(t.splitting.getByLabel('Bill type')).toBeVisible();
	await saved.release();
	await expect(t.payments).toContainText('$13');
	await page.waitForTimeout(200);
	await expect(t.splitting.getByLabel('Bill type')).toBeVisible();
});

test('a save that fails late says so in no other form', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill failures');
	await t.openSplit();
	const path = new RegExp(`/api/v1/bills/${t.alpha.id}/split$`);
	const failing = await hold(page, 'PUT', path, true);
	await t.splitting.getByRole('button', { name: 'Save' }).click();
	await failing.answered;
	await page.keyboard.press('Escape');
	await expect(t.splitting).toBeHidden();
	await t.openSplit();
	await expect(t.splitting.getByRole('button', { name: 'Save' })).toBeEnabled();
	await failing.release();
	await page.waitForTimeout(500);
	await expect(t.splitting.getByRole('alert')).toHaveCount(0);
});

test('a save that fails after its popup closed says so on the page', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill lines');
	const main = page.getByRole('main');
	const splitPath = new RegExp(`/api/v1/bills/${t.alpha.id}/split$`);
	await t.openSplit();
	const split = await hold(page, 'PUT', splitPath, true);
	await t.splitting.getByRole('button', { name: 'Save' }).click();
	await split.answered;
	await page.keyboard.press('Escape');
	await expect(t.splitting).toBeHidden();
	await split.release();
	await expect(main.getByRole('alert')).toHaveText('The split could not be saved. Try again.');

	// The next form starts without it, and says its own.
	await menuItem(page, 'Edit');
	await expect(main.getByRole('alert')).toHaveCount(0);
	const edit = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${t.alpha.id}$`), true);
	await t.editing.getByRole('button', { name: 'Save' }).click();
	await edit.answered;
	await page.keyboard.press('Escape');
	await expect(t.editing).toBeHidden();
	await edit.release();
	await expect(main.getByRole('alert')).toHaveText('The bill could not be saved. Try again.');
});

test('a save that fails after a move names its bill on the next one', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill names');
	const main = page.getByRole('main');
	const fails = async (path: RegExp, save: () => Promise<void>, text: string) => {
		const held = await hold(page, 'PUT', path, true);
		await save();
		await held.answered;
		await t.toBeta();
		await held.release();
		await expect(main.getByRole('status').filter({ hasText: text })).toBeVisible();
		await expect(main.getByRole('alert')).toHaveCount(0);
		await page.goBack();
		await expect(t.alphaTitle).toBeVisible();
		await expect(main.getByText(text)).toHaveCount(0);
	};
	await t.openSplit();
	await fails(
		new RegExp(`/api/v1/bills/${t.alpha.id}/split$`),
		() => t.splitting.getByRole('button', { name: 'Save' }).click(),
		'Alpha bill: The split could not be saved.'
	);
	await menuItem(page, 'Edit');
	await fails(
		new RegExp(`/api/v1/bills/${t.alpha.id}$`),
		() => t.editing.getByRole('button', { name: 'Save' }).click(),
		'Alpha bill: The bill could not be saved.'
	);
});

test('a save that fails after the person left says so where they are', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill leavers');
	const text = 'Alpha bill: The bill could not be saved. Try again.';
	const notice = page.getByRole('main').getByRole('status').filter({ hasText: text });
	for (const on of ['list', 'other bill']) {
		await page.goto('/bills');
		await billRow(page, 'Alpha bill').getByRole('link', { name: 'Alpha bill' }).click();
		await expect(t.alphaTitle).toBeVisible();
		await menuItem(page, 'Edit');
		const held = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${t.alpha.id}$`), true);
		await t.editing.getByRole('button', { name: 'Save' }).click();
		await held.answered;
		await page.goBack();
		await expect(billRow(page, 'Alpha bill')).toBeVisible();
		if (on === 'other bill') await t.toBeta();
		await held.release();
		await expect(notice).toBeVisible();
	}
	// Said once.
	await follow(page, '/bills');
	await expect(billRow(page, 'Alpha bill')).toBeVisible();
	await expect(notice).toHaveCount(0);
});

test('saves that fail after the person left are said on any screen', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill travellers');
	const main = page.getByRole('main');
	const said = (name: string) =>
		main.getByRole('status').getByText(`${name}: The bill could not be saved. Try again.`);
	const saving = async (id: number) => {
		await menuItem(page, 'Edit');
		const held = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${id}$`), true);
		await t.editing.getByRole('button', { name: 'Save' }).click();
		await held.answered;
		return held;
	};
	const alpha = await saving(t.alpha.id);
	await t.toBeta();
	const beta = await saving(t.beta.id);
	await follow(page, '/profile');
	await expect(page).toHaveURL(/\/profile/);
	await expect(t.betaTitle).toHaveCount(0);
	await alpha.release();
	await beta.release();

	// One line for each bill, where the person is, and only once.
	await expect(said('Alpha bill')).toBeVisible();
	await expect(said('Beta bill')).toBeVisible();
	await follow(page, `/bills/${t.beta.id}`);
	await expect(page.getByRole('heading', { name: 'Beta bill', level: 1 })).toBeVisible();
	await expect(said('Alpha bill')).toHaveCount(0);
});

test.describe('without the saved pages', () => {
	// The service worker answers for a screen's code, so a slow one needs it off.
	test.use({ serviceWorkers: 'block' });

	test('a save that fails on the way to another screen is still said', async ({ page }, info) => {
		const t = await twoBills(page, info, 'Bill commuters');
		await menuItem(page, 'Edit');
		const save = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${t.alpha.id}$`), true);
		await t.editing.getByRole('button', { name: 'Save' }).click();
		await save.answered;
		// Income is still loading when the answer comes.
		const code = await hold(page, 'GET', /\/_app\/immutable\/nodes\/.*\.js$/);
		await follow(page, '/income');
		await code.answered;
		await save.release();
		await page.waitForTimeout(300);
		await code.release();
		await expect(page.getByRole('heading', { name: 'Income', level: 1 })).toBeVisible();
		await expect(
			page.getByRole('status').getByText('Alpha bill: The bill could not be saved. Try again.')
		).toBeVisible();
	});
});

test('a due date that fails to save after a move names its bill', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill dues');
	const today = await todayOf(page.request);
	const cash = await addCash(page.request, 'Dues cash', addDays(today, -5));
	const tx = await ok<{ id: number }>(
		await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
			headers: origin,
			data: { postedOn: today, amountCents: -1200, description: 'ALPHA CO' }
		})
	);
	const notice = page.getByRole('main').getByRole('status');
	const dues = new RegExp(`/api/v1/bills/${t.alpha.id}/dues/`);
	const fails = async (method: string, path: RegExp, act: () => Promise<void>, text: string) => {
		const held = await hold(page, method, path, true);
		await act();
		await held.answered;
		await t.toBeta();
		await held.release();
		await expect(notice.getByText(`Alpha bill: ${text}`)).toBeVisible();
		await page.goBack();
		await expect(t.alphaTitle).toBeVisible();
	};
	await fails(
		'PATCH',
		dues,
		async () => {
			await rowAction(t.payments, longDay(today), 'Edit');
			await t.payments.getByLabel('Comment').fill('Late');
			await t.payments.getByRole('button', { name: 'Save' }).click();
		},
		'The due date could not be saved. Try again.'
	);
	await fails(
		'PATCH',
		dues,
		() => rowAction(t.payments, longDay(today), 'Paid another way'),
		'Paid another way could not be saved. Try again.'
	);
	const linked = await page.request.post(`/api/v1/transactions/${tx.id}/links`, {
		headers: origin,
		data: { kind: 'bill', billId: t.alpha.id, scheduledOn: today }
	});
	expect(linked.ok(), await linked.text()).toBe(true);
	await page.reload();
	await fails(
		'DELETE',
		new RegExp(`/api/v1/transactions/${tx.id}/links$`),
		async () => {
			await openRow(t.payments, longDay(today));
			await t.payments.getByRole('button', { name: /^Unlink/ }).click();
		},
		'The link could not be removed. Try again.'
	);
});

test('a stale save whose popup closed shows the bill as it is now', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill stale');
	const now = await ok<{ revision: number; firstOn: string }>(
		await page.request.get(`/api/v1/bills/${t.alpha.id}`)
	);
	await menuItem(page, 'Edit');
	await t.editing.getByLabel('Amount').fill('14');
	await ok(
		await page.request.put(`/api/v1/bills/${t.alpha.id}`, {
			headers: origin,
			data: {
				name: 'Alpha bill',
				expectedCents: 7700,
				firstOn: now.firstOn,
				repeat: 'monthly',
				revision: now.revision
			}
		})
	);
	const held = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${t.alpha.id}$`));
	await t.editing.getByRole('button', { name: 'Save' }).click();
	await held.answered;
	await page.keyboard.press('Escape');
	await held.release();
	await expect(page.getByRole('main').getByRole('alert')).toContainText('could not be saved');
	await expect(t.payments).toContainText('$77');
	await menuItem(page, 'Edit');
	await expect(t.editing.getByLabel('Amount')).toHaveValue('77.00');
	await t.editing.getByLabel('Amount').fill('78');
	await t.editing.getByRole('button', { name: 'Save' }).click();
	await expect(t.editing).toBeHidden();
	await expect(t.payments).toContainText('$78');
});

test('a new amount is not offered over an open popup', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill offers');
	const today = await todayOf(page.request);
	await rowAction(t.payments, longDay(today), 'Edit');
	await t.payments.getByLabel('Actual amount').fill('12');
	const due = await hold(page, 'PATCH', new RegExp(`/api/v1/bills/${t.alpha.id}/dues/`));
	await t.payments.getByRole('button', { name: 'Save' }).click();
	await due.answered;
	await menuItem(page, 'Edit');
	await expect(t.editing).toBeVisible();
	await due.release();
	await expect(t.payments).toContainText('$12');
	await page.waitForTimeout(300);
	await expect(page.getByRole('dialog', { name: /as the expected amount/ })).toHaveCount(0);
	await expect(t.editing).toBeVisible();
});

test('a bill in another currency shows no dollars on other screens', async ({ page }, info) => {
	await signInNew(page, info, 'Bill euro alerts');
	const today = await todayOf(page.request);
	const cash = await addCash(page.request, 'Lisbon cash', addDays(today, -5));
	const add = async (name: string, expectedCents: number, firstOn: string) =>
		ok<{ id: number }>(
			await page.request.post('/api/v1/bills', {
				headers: origin,
				data: { name, expectedCents, firstOn, repeat: 'never', paidFromAccountId: cash.id }
			})
		);
	const spend = async (description: string, amountCents: number, postedOn: string) =>
		ok<{ id: number }>(
			await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
				headers: origin,
				data: { postedOn, amountCents, description }
			})
		);
	const water = await add('Lisbon water', 4500, addDays(today, -4));
	const paid = await spend('AGUAS', -5500, addDays(today, -4));
	const linked = await page.request.post(`/api/v1/transactions/${paid.id}/links`, {
		headers: origin,
		data: { kind: 'bill', billId: water.id, scheduledOn: addDays(today, -4) }
	});
	expect(linked.ok(), await linked.text()).toBe(true);
	await add('Lisbon rent', 6500, addDays(today, -1));
	await spend('LISBON RENT', -6400, today);
	// The bank sets an account's currency, so the answers are changed here.
	await page.context().route(/\/api\/v1\//, async (route) => {
		if (route.request().method() !== 'GET') return route.fallback();
		const response = await route.fetch();
		const text = (await response.text()).replaceAll('"currency":"USD"', '"currency":"EUR"');
		await route.fulfill({ response, body: text });
	});

	const main = page.getByRole('main');
	await page.goto('/overview');
	await expect(main.getByText('65 EUR left to pay')).toBeVisible();

	await page.goto('/suggestions');
	await expect(main.getByText('Lisbon water was 55 EUR, not 45 EUR as expected')).toBeVisible();
	await expect(main.getByText('Total 65 EUR')).toBeVisible();
	await expect(main.getByText('1.00 EUR less than the bill, 1 day apart')).toBeVisible();
	await expect(main).not.toContainText('$', { useInnerText: true });

	await page.goto(`/accounts/${cash.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(transactionRow(list, 'Lisbon water')).toContainText('-55 EUR');
	const below = await openRow(list, 'Lisbon water');
	await expect(below).toContainText('10.00 EUR more than expected');
	await expect(list).not.toContainText('$', { useInnerText: true });
});

/** The bank sets an account's currency, so the answers that name one are changed here. */
async function inEuros(page: Page, name: string) {
	await page.context().route(/\/api\/v1\/(accounts(\/\d+)?|bills\/\d+)$/, async (route) => {
		if (route.request().method() !== 'GET') return route.fallback();
		const response = await route.fetch();
		const change = (v: { name: string }) =>
			v.name === name
				? JSON.parse(JSON.stringify(v).replaceAll('"currency":"USD"', '"currency":"EUR"'))
				: v;
		const got = await response.json();
		await route.fulfill({ response, json: Array.isArray(got) ? got.map(change) : change(got) });
	});
}

test('an amount never goes to an account in another currency', async ({ page }, info) => {
	await signInNew(page, info, 'Bill two currencies');
	const today = await todayOf(page.request);
	const home = await addCash(page.request, 'Home cash', today);
	const lisbon = await addCash(page.request, 'Lisbon cash', today);
	const bill = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name: 'Phone',
				expectedCents: 6500,
				firstOn: today,
				repeat: 'monthly',
				paidFromAccountId: home.id
			}
		})
	);
	await inEuros(page, 'Lisbon cash');
	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'Edit');
	const edit = page.getByRole('dialog', { name: 'Edit bill' });
	const amount = edit.getByLabel('Amount');
	const from = edit.getByLabel('Paid from', { exact: true });
	await expect(amount).toHaveValue('65.00');
	await from.selectOption({ label: 'Lisbon cash' });
	await expect(amount).toHaveValue('');
	await expect(edit).toContainText('EUR');
	await edit.getByRole('button', { name: 'Save' }).click();
	await expect(edit.getByText('Enter an amount like 12.50.')).toBeVisible();
	await amount.fill('45');
	await from.selectOption({ label: 'Home cash' });
	await expect(amount).toHaveValue('65.00');
	// Without an account the bill stays in the currency it has.
	await from.selectOption({ index: 0 });
	await expect(amount).toHaveValue('65.00');
	await from.selectOption({ label: 'Lisbon cash' });
	await expect(amount).toHaveValue(/^45(\.00)?$/);
	const sent = page.waitForRequest((r) => r.method() === 'PUT');
	await edit.getByRole('button', { name: 'Save' }).click();
	expect((await sent).postDataJSON()).toMatchObject({
		expectedCents: 4500,
		paidFromAccountId: lisbon.id
	});

	// A new bill that is already paid has two amounts.
	await page.goto('/add');
	const main = page.getByRole('main');
	await main.getByLabel('Amount', { exact: true }).fill('12');
	await main.getByLabel('Already paid').check();
	await main.getByLabel('Actual amount').fill('13');
	await main.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Lisbon cash' });
	await expect(main.getByLabel('Amount', { exact: true })).toHaveValue('');
	await expect(main.getByLabel('Actual amount')).toHaveValue('');
	await main.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Home cash' });
	await expect(main.getByLabel('Amount', { exact: true })).toHaveValue('12.00');
	await expect(main.getByLabel('Actual amount')).toHaveValue(/^13(\.00)?$/);

	// Already paid starts from the amount again, whichever account showed at the time.
	await main.getByLabel('Already paid').uncheck();
	await main.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Lisbon cash' });
	await main.getByLabel('Already paid').check();
	await expect(main.getByLabel('Actual amount')).toHaveValue('');
	await main.getByLabel('Paid from', { exact: true }).selectOption({ label: 'Home cash' });
	await expect(main.getByLabel('Actual amount')).toHaveValue(/^12(\.00)?$/);

	// What is typed on an account is in its currency.
	await page.goto(`/accounts/${lisbon.id}`);
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const adding = page.getByRole('dialog', { name: 'Add a transaction' });
	await expect(adding).toContainText('EUR');
	await expect(adding).not.toContainText('$', { useInnerText: true });
});

test('a new name leaves the euros of a bill without an account', async ({ page }, info) => {
	await signInNew(page, info, 'Bill lost euros');
	const today = await todayOf(page.request);
	await addCash(page.request, 'Home cash', today);
	const bill = await addOwn(page.request, 'Lisbon rent', 6500, today);
	await inEuros(page, 'Lisbon rent');
	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'Edit');
	const edit = page.getByRole('dialog', { name: 'Edit bill' });
	await expect(edit.getByLabel('Amount')).toHaveValue('65.00');
	await expect(edit).toContainText('EUR');
	await expect(edit).not.toContainText('$', { useInnerText: true });
	await edit.getByLabel('Name').fill('Lisbon flat');
	const sent = page.waitForRequest((r) => r.method() === 'PUT');
	await edit.getByRole('button', { name: 'Save' }).click();
	const body = (await sent).postDataJSON();
	expect(body).toMatchObject({ name: 'Lisbon flat', expectedCents: 6500 });
	expect(body).not.toHaveProperty('paidFromAccountId');
});

test('a refused expected amount stays typed beside its reason', async ({ page }, info) => {
	await signInNew(page, info, 'Bill refused amount');
	const today = await todayOf(page.request);
	const bill = await addOwn(page.request, 'Phone', 6500, today);
	const detail = 'Once it is not paid, this due date is in US dollars, as its bill is.';
	await page.context().route(/\/bills\/\d+\/dues\//, (route) =>
		route.fulfill({
			status: 422,
			contentType: 'application/problem+json',
			body: JSON.stringify({
				title: 'Unprocessable Entity',
				status: 422,
				field: 'expectedCents',
				detail
			})
		})
	);
	await page.goto(`/bills/${bill.id}`);
	const main = page.getByRole('main');
	await rowAction(page.getByRole('region', { name: 'Payments' }), longDay(today), 'Edit');
	await main.getByLabel('Expected amount').fill('81');
	await main.getByRole('button', { name: 'Save' }).click();
	await expect(main.getByLabel('Expected amount')).toHaveAccessibleDescription(detail);
	await expect(main.getByLabel('Expected amount')).toHaveValue('81.00');
});

test('money in another currency goes to no group', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Bill euro links');
	const today = await todayOf(page.request);
	const group = await ownGroup(page.request, name);
	const cash = await addCash(page.request, 'Lisbon cash', addDays(today, -5));
	await ok(
		await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
			headers: origin,
			data: { postedOn: addDays(today, -1), amountCents: -1200, description: 'CAFE' }
		})
	);
	const types = await ok<{ id: number }[]>(
		await page.request.get(`/api/v1/groups/${group.id}/bill-types`)
	);
	const me = await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me'));
	const shared = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name: 'Lisbon power',
				expectedCents: 5000,
				firstOn: today,
				repeat: 'monthly',
				paidFromAccountId: cash.id,
				split: {
					groupId: group.id,
					billTypeId: types[0]!.id,
					payerId: me.person.id,
					fromOn: today
				}
			}
		})
	);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	const button = transactions.getByRole('button', { name: 'Split this transaction' });
	await page.goto(`/accounts/${cash.id}`);
	await expect(button).toBeVisible();

	// The bank sets an account's currency, so the answers are changed here.
	await page.context().route(/\/api\/v1\/accounts(\/\d+)?$/, async (route) => {
		if (route.request().method() !== 'GET') return route.fallback();
		const response = await route.fetch();
		const text = (await response.text()).replaceAll('"currency":"USD"', '"currency":"EUR"');
		await route.fulfill({ response, body: text });
	});
	await page.goto(`/accounts/${cash.id}`);
	await rowAction(transactions, 'CAFE', 'Link');
	await expect(button).toHaveCount(0);
	await expect(
		transactions.getByText('You have no bill that this transaction can pay.')
	).toBeVisible();

	// The split of a bill stays in dollars, whatever its account is in.
	await page.goto(`/bills/${shared.id}`);
	await menuItem(page, 'Edit');
	const edit = page.getByRole('dialog', { name: 'Edit bill' });
	await expect(edit.getByLabel('Paid from', { exact: true })).toContainText('Lisbon cash');
	await expect(edit).not.toContainText('EUR');
});

test('the end of a save takes no focus on another bill', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Bill focus');
	await t.openSplit();
	const split = await hold(page, 'PUT', new RegExp(`/api/v1/bills/${t.alpha.id}/split$`));
	await t.splitting.getByRole('button', { name: 'Save' }).click();
	await split.answered;
	await t.toBeta();
	await expect(page.locator('#split-title')).toBeVisible();
	await split.release();
	await page.waitForTimeout(500);
	await expect(page.locator('#split-title')).not.toBeFocused();
});

test('a bill shows without waiting for the loans it could be', async ({ page }, info) => {
	await signInNew(page, info, 'Bill loans');
	const today = await todayOf(page.request);
	await addLoan(page.request, 'Boat loan', today);
	const bill = await addOwn(page.request, 'Boat payment', 9000, today);
	await page.context().route(/\/api\/v1\/accounts\/\d+\/details$/, () => {});
	await page.goto(`/bills/${bill.id}`);
	await expect(page.getByRole('heading', { name: 'Boat payment', level: 1 })).toBeVisible();
	await menuItem(page, 'This is a loan payment');
	await expect(
		page.getByRole('dialog', { name: 'This is a loan payment' }).getByLabel('Account')
	).toContainText('Boat loan');
});

/** Goes to Income while an answer is held, and stays there when it comes. */
async function staysOnIncome(page: Page, held: Awaited<ReturnType<typeof hold>>) {
	const income = page.getByRole('heading', { name: 'Income', level: 1 });
	await held.answered;
	await follow(page, '/income');
	await expect(income).toBeVisible();
	await held.release();
	await page.waitForTimeout(500);
	await expect(page).toHaveURL(/\/income$/);
	await expect(income).toBeVisible();
}

test('a late answer never pulls the person off another screen', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Late answers');
	const bill = await addOwn(page.request, `Late ${s.name}`, 1000, s.today);
	await page.goto(`/bills/${bill.id}`);
	await menuItem(page, 'Delete');
	const removed = await hold(page, 'DELETE', new RegExp(`/api/v1/bills/${bill.id}$`));
	await page
		.getByRole('dialog', { name: 'Delete this bill?' })
		.getByRole('button', { name: 'Delete' })
		.click();
	await staysOnIncome(page, removed);

	await page.goto(`/add?group=${s.groupId}`);
	await page.getByLabel('Name').fill(`Added late ${s.name}`);
	await page.getByLabel('Amount', { exact: true }).fill('9');
	await expect(page.getByLabel('Bill type')).toBeVisible();
	const added = await hold(page, 'POST', /\/api\/v1\/bills$/);
	await page.getByRole('button', { name: 'Save' }).click();
	await staysOnIncome(page, added);
});

test("mark a card's payoff Paid another way and take it back", async ({ page }, info) => {
	await signInNew(page, info, 'Bill card');
	const today = await todayOf(page.request);
	const card = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Travel card',
				kind: 'card',
				startingBalanceCents: -30000,
				startingOn: addDays(today, -50)
			}
		})
	);
	const details = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay: Number(today.slice(8)), rateBp: 2499, minPaymentCents: 3500 }
	});
	expect(details.ok(), await details.text()).toBe(true);
	const list = await ok<{ id: number; accountId?: number }[]>(
		await page.request.get('/api/v1/bills')
	);
	const id = list.find((b) => b.accountId === card.id)!.id;

	// A new account has no past due dates, so the answers are given a payment
	// that is made and a payoff that is overdue, on one day.
	const late = addDays(today, -3);
	const past = {
		scheduledOn: late,
		dueOn: late,
		expectedCents: 3500,
		actualCents: 3500,
		leftCents: 0,
		currency: 'USD',
		status: 'paid',
		comment: '',
		transactions: [],
		settled: false,
		can: { change: false, portions: false, handled: false }
	};
	let marked = false;
	const asked: string[] = [];
	let moves: { postedOn: string; amountCents: number; yours: boolean; countsFor: string[] }[] = [];
	const payoff = () => ({
		...past,
		expectedCents: 82000,
		actualCents: undefined,
		leftCents: marked ? 0 : 82000,
		status: marked ? 'handled' : 'overdue',
		payoff: true,
		promotionId: 12,
		promotionName: 'Tent',
		can: { ...past.can, handled: true }
	});
	await page.context().route(new RegExp(`/api/v1/bills/${id}$`), async (route) => {
		const response = await route.fetch();
		const bill = (await response.json()) as { dues: object[] };
		const overdueCount = marked ? 0 : 1;
		await route.fulfill({
			response,
			json: { ...bill, overdueCount, dues: [past, payoff(), ...bill.dues] }
		});
	});
	await page.context().route(/\/handled\//, async (route) => {
		const method = route.request().method();
		asked.push(`${method} ${route.request().url()}`);
		if (method === 'GET') return route.fulfill({ json: moves });
		marked = method === 'POST';
		await route.fulfill({ status: 204 });
	});
	await page.goto(`/bills/${id}`);

	// Review opens the payoff, not the payment of the same day.
	await page.getByRole('button', { name: 'Review' }).click();
	const payments = page.getByRole('region', { name: 'Payments' });
	const button = payments.getByRole('button', { name: `Details for ${longDay(late)}, payoff` });
	await expect(button).toBeFocused();
	await expect(payments.locator('button[aria-expanded="true"]')).toHaveCount(1);
	const row = button.locator('xpath=ancestor::tr');
	await payments.getByRole('button', { name: 'Paid another way', exact: true }).click();
	await expect(row).toContainText('Paid another way');
	await payments.getByRole('button', { name: 'Undo Paid another way' }).click();
	await expect(row).toContainText('Overdue');
	const path = `/api/v1/accounts/${card.id}/handled/${late}?payoff=true&promotionId=12`;
	expect(asked.map((a) => a.replace(/ http:\/\/[^/]+/, ' '))).toEqual([
		`POST ${path}`,
		`GET ${path}`,
		`DELETE ${path}`
	]);

	// An undo that moves a payment asks first.
	await payments.getByRole('button', { name: 'Paid another way', exact: true }).click();
	moves = [{ postedOn: today, amountCents: 82000, yours: false, countsFor: [late] }];
	const undo = payments.getByRole('button', { name: 'Undo Paid another way' });
	await undo.click();
	const question = page.getByRole('dialog', { name: 'Undo Paid another way?' });
	await expect(question).toContainText(
		`The ${longDay(today)} payment then counts for ${longDay(late)}.`
	);
	await question.getByRole('button', { name: 'Cancel' }).click();
	await expect(undo).toBeFocused();
	await undo.click();
	await question.getByRole('button', { name: 'Undo', exact: true }).click();
	await expect(row).toContainText('Overdue');
	await expect(question).toHaveCount(0);

	// The link opens the details that set the amount and the due day.
	await page.getByRole('link', { name: 'Travel card details' }).click();
	await expect(page.getByRole('dialog', { name: 'Details' })).toBeVisible();
	await expect(page).toHaveURL(new RegExp(`/accounts/${card.id}$`));
});

test('someone who shares only the account sees a split bill without its name', async ({
	page,
	browser
}, info) => {
	const name = await signInNew(page, info, 'Hidden names');
	const today = await todayOf(page.request);
	const group = await ownGroup(page.request, name);
	const cash = await addCash(page.request, 'Shared cash', today);
	const other = await browser.newContext();
	try {
		const p = await other.newPage();
		await signInNew(p, info, 'Hidden reader');
		const me = await ok<{ person: { id: number } }>(await p.request.get('/api/v1/me'));
		const mine = await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me'));
		const share = await page.request.put(`/api/v1/accounts/${cash.id}/shares/${me.person.id}`, {
			headers: origin,
			data: { rights: 'edit' }
		});
		expect(share.status(), await share.text()).toBe(204);
		const types = await ok<{ id: number }[]>(
			await page.request.get(`/api/v1/groups/${group.id}/bill-types`)
		);
		const bill = await ok<{ id: number }>(
			await page.request.post('/api/v1/bills', {
				headers: origin,
				data: {
					name: 'Surprise party',
					expectedCents: 8000,
					firstOn: today,
					repeat: 'monthly',
					paidFromAccountId: cash.id,
					split: { groupId: group.id, billTypeId: types[0]!.id, payerId: mine.person.id }
				}
			})
		);
		await p.goto(`/bills/${bill.id}`);
		await expect(p.getByRole('heading', { name: 'Split bill', level: 1 })).toBeVisible();
		const main = p.getByRole('main');
		await expect(main.getByText('$80').first()).toBeVisible();
		await expect(main).not.toContainText('Surprise party');
		await expect(p.getByRole('button', { name: 'Bill menu' })).toHaveCount(0);
		await expect(p.getByRole('button', { name: 'Split this bill' })).toHaveCount(0);
		await p.goto('/bills');
		await expect(billRow(p, 'Split bill')).toContainText('$80');

		// The account lists it as coming. Only someone who can open it gets a link.
		const coming = (on: Page, what: string) =>
			on
				.getByRole('region', { name: 'Transactions' })
				.getByRole('row')
				.filter({ hasText: what })
				.first();
		await p.goto(`/accounts/${cash.id}`);
		const row = coming(p, 'Split bill');
		await expect(row.getByText('Expected', { exact: true })).toBeVisible();
		await expect(row.getByText('-$80', { exact: true })).toBeVisible();
		await expect(row).toHaveCSS('cursor', 'default');
		await row.getByRole('cell').nth(1).click();
		await expect(p).toHaveURL(new RegExp(`/accounts/${cash.id}$`));
		await expect(p.getByRole('main')).not.toContainText('Surprise party');
		await expect(row.getByRole('link')).toHaveCount(0);
		await page.goto(`/accounts/${cash.id}`);
		await expect(coming(page, 'Surprise party').getByRole('link')).toHaveAttribute(
			'href',
			new RegExp(`^/bills/${bill.id}\\?due=`)
		);

		// An editor of the account may move a private bill off it, and then no
		// longer sees the bill. The notice has its new name.
		const own = await ok<{ id: number }>(
			await page.request.post('/api/v1/bills', {
				headers: origin,
				data: {
					name: 'Storage',
					expectedCents: 4000,
					firstOn: today,
					repeat: 'monthly',
					paidFromAccountId: cash.id
				}
			})
		);
		await p.goto(`/bills/${own.id}`);
		await menuItem(p, 'Edit');
		const popup = p.getByRole('dialog', { name: 'Edit bill' });
		await popup.getByLabel('Name', { exact: true }).fill('Storage unit');
		await popup
			.getByLabel('Paid from', { exact: true })
			.selectOption({ label: `${name}'s default paying account` });
		await popup.getByRole('button', { name: 'Save' }).click();
		await expect(p).toHaveURL(/\/bills$/);
		await expect(p.getByText('Storage unit is saved. You no longer see it.')).toBeVisible();
	} finally {
		await other.close();
	}
});

test('a bill deleted or changed elsewhere is read again', async ({ page }, info) => {
	await signInNew(page, info, 'Bill elsewhere');
	const today = await todayOf(page.request);
	const due = addDays(today, -1);
	const popup = page.getByRole('dialog', { name: 'Edit bill' });
	const remove = async (id: number) =>
		expect((await page.request.delete(`/api/v1/bills/${id}`, { headers: origin })).status()).toBe(
			204
		);
	const change = async (id: number, name: string, cents: number) => {
		const now = await ok<{ revision: number }>(await page.request.get(`/api/v1/bills/${id}`));
		await ok(
			await page.request.put(`/api/v1/bills/${id}`, {
				headers: origin,
				data: {
					name,
					expectedCents: cents,
					firstOn: due,
					repeat: 'monthly',
					revision: now.revision
				}
			})
		);
	};

	const edited = await addOwn(page.request, 'Edited late', 1000, due);
	await page.goto(`/bills/${edited.id}`);
	await menuItem(page, 'Edit');
	await popup.getByLabel('Amount', { exact: true }).fill('11');
	await remove(edited.id);
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(page).toHaveURL(/\/bills$/);
	await expect(page.getByText('You no longer see Edited late.')).toBeVisible();

	const deleted = await addOwn(page.request, 'Deleted twice', 1000, due);
	await page.goto(`/bills/${deleted.id}`);
	await menuItem(page, 'Delete');
	await remove(deleted.id);
	await page
		.getByRole('dialog', { name: 'Delete this bill?' })
		.getByRole('button', { name: 'Delete' })
		.click();
	await expect(page).toHaveURL(/\/bills$/);
	await expect(page.getByText('You no longer see Deleted twice.')).toBeVisible();

	// Cancel after a refused save leaves the page with the new values.
	const stale = await addOwn(page.request, 'Paper', 1000, due);
	await page.goto(`/bills/${stale.id}`);
	await menuItem(page, 'Edit');
	await popup.getByLabel('Amount', { exact: true }).fill('12');
	await change(stale.id, 'Newspaper', 1300);
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup.getByRole('alert')).toHaveText('This bill changed. Check it and save again.');
	await popup.getByRole('button', { name: 'Cancel' }).click();
	await expect(page.getByRole('heading', { name: 'Newspaper', level: 1 })).toBeVisible();

	// So does the offer of a new amount, which can then be taken.
	const payments = page.getByRole('region', { name: 'Payments' });
	await rowAction(payments, longDay(due), 'Edit');
	await payments.getByLabel('Actual amount', { exact: true }).fill('20');
	await payments.getByRole('button', { name: 'Save' }).click();
	const offer = page.getByRole('dialog', { name: 'Use $20 as the expected amount from now on?' });
	await expect(offer).toContainText('Newspaper expects $13');
	await change(stale.id, 'Newspaper', 1400);
	await offer.getByRole('button', { name: 'Use $20' }).click();
	await expect(offer.getByRole('alert')).toHaveText('This bill changed. Check it and save again.');
	await expect(offer).toContainText('Newspaper expects $14');
	await offer.getByRole('button', { name: 'Use $20' }).click();
	await expect(offer).toBeHidden();
	const next = await ok<{ expectedCents: number }>(
		await page.request.get(`/api/v1/bills/${stale.id}`)
	);
	expect(next.expectedCents).toBe(2000);
});

test('a half-filled due date form stays while other rows open', async ({ page }, info) => {
	await signInNew(page, info, 'Bill half');
	const today = await todayOf(page.request);
	const first = addDays(today, -40);
	const bill = await addOwn(page.request, 'Water', 1000, first);
	const later = bill.dues.find((d) => d.dueOn > first)!.dueOn;
	await page.goto(`/bills/${bill.id}?due=${first}`);
	const payments = page.getByRole('region', { name: 'Payments' });

	// The address of an alert opens the overdue due date.
	const row = transactionRow(payments, longDay(first));
	await expect(row.getByRole('button', { name: /^Details/ })).toBeFocused();
	await expect(row).toContainText('Overdue');
	const below = await openRow(payments, longDay(first));
	// Review does too, though a later one is above it.
	await page.keyboard.press('Enter');
	await expect(row.getByRole('button', { name: /^Details/ })).toHaveAttribute(
		'aria-expanded',
		'false'
	);
	await page.getByRole('button', { name: 'Review' }).click();
	await expect(row.getByRole('button', { name: /^Details/ })).toBeFocused();
	await expect(payments.locator('button[aria-expanded="true"]')).toHaveCount(1);
	await below.getByRole('button', { name: 'Edit' }).click();
	await below.getByLabel('Comment').fill('Asked the plumber');
	// A click on the row closes it, and so does nothing to the form.
	await row.getByText('Overdue').filter({ visible: true }).click();
	await expect(below.getByLabel('Comment')).toBeHidden();
	await rowAction(payments, longDay(later), 'Edit');
	await openRow(payments, longDay(first));
	await expect(below.getByLabel('Comment')).toHaveValue('Asked the plumber');
	await below.getByRole('button', { name: 'Save' }).click();
	await expect(below.getByText('Asked the plumber')).toBeVisible();
	await expect(below.getByRole('button', { name: 'Edit' })).toBeFocused();
});

test('the focus follows a split', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Bill focus');
	const today = await todayOf(page.request);
	await ownGroup(page.request, name);
	const loan = await addLoan(page.request, 'Kayak loan', today);
	const list = await ok<{ id: number; accountId?: number }[]>(
		await page.request.get('/api/v1/bills')
	);
	await page.goto(`/bills/${list.find((b) => b.accountId === loan.id)!.id}`);
	const popup = page.getByRole('dialog', { name: 'Split this bill' });
	const ask = page.getByRole('dialog', { name: 'Split Kayak loan?' });
	await page.getByRole('button', { name: 'Split this bill' }).click();

	// A refusal after the question shows in the form behind it.
	await page.context().route('**/api/v1/bills/*/split', (route) => route.abort(), { times: 1 });
	await popup.getByRole('button', { name: 'Save' }).click();
	await ask.getByRole('button', { name: 'Split', exact: true }).click();
	await expect(ask).toBeHidden();
	await expect(popup.getByRole('alert')).toBeFocused();
	await popup.getByRole('button', { name: 'Save' }).click();
	await ask.getByRole('button', { name: 'Split', exact: true }).click();
	await expect(popup).toBeHidden();
	await expect(page.getByRole('heading', { name: 'Split', exact: true })).toBeFocused();
	await page.getByRole('button', { name: 'End split' }).click();
	await page
		.getByRole('dialog', { name: 'End this split?' })
		.getByRole('button', { name: 'End split' })
		.click();
	await expect(page.getByRole('button', { name: 'Split this bill' })).toBeFocused();
});

test('a late save of a split transaction leaves the next screen alone', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Late entry');
	const today = await todayOf(page.request);
	const me = await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me'));
	const group = await ownGroup(page.request, name);
	const types = await ok<{ id: number }[]>(
		await page.request.get(`/api/v1/groups/${group.id}/bill-types`)
	);
	const cash = await addCash(page.request, 'Entry cash', addDays(today, -5));
	const spent = await ok<{ id: number }>(
		await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
			headers: origin,
			data: { postedOn: today, amountCents: -1500, description: 'CORNER SHOP' }
		})
	);
	const entry = await ok<{ entryId: number }>(
		await page.request.put(`/api/v1/transactions/${spent.id}/split`, {
			headers: origin,
			data: { groupId: group.id, billTypeId: types[0]!.id, payerId: me.person.id }
		})
	);
	await page.goto(`/splits?group=${group.id}&entry=${entry.entryId}`);
	await page.getByLabel('Comment').fill('Lunch');
	const saved = await hold(
		page,
		'PATCH',
		new RegExp(`/groups/${group.id}/entries/${entry.entryId}$`)
	);
	await page.getByRole('button', { name: 'Save' }).click();
	await staysOnIncome(page, saved);
});

test('a split that ended elsewhere leaves the page', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Split gone');
	const today = await todayOf(page.request);
	const me = await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me'));
	const group = await ownGroup(page.request, name);
	const types = await ok<{ id: number }[]>(
		await page.request.get(`/api/v1/groups/${group.id}/bill-types`)
	);
	const loan = await addLoan(page.request, 'Canoe loan', today);
	const list = await ok<{ id: number; accountId?: number }[]>(
		await page.request.get('/api/v1/bills')
	);
	const id = list.find((b) => b.accountId === loan.id)!.id;
	const bill = await ok<{ dues: { scheduledOn: string }[] }>(
		await page.request.get(`/api/v1/bills/${id}`)
	);
	const url = `/api/v1/bills/${id}/split`;
	const split = page.getByRole('region', { name: 'Split' });
	const message = 'No group splits this bill.';
	const shownSplit = async () => {
		await ok(
			await page.request.put(url, {
				headers: origin,
				data: {
					groupId: group.id,
					billTypeId: types[0]!.id,
					payerId: me.person.id,
					fromOn: bill.dues[0]!.scheduledOn
				}
			})
		);
		await page.goto(`/bills/${id}`);
		await expect(split).toBeVisible();
	};

	await shownSplit();
	await page.getByRole('button', { name: 'End split' }).click();
	await ok(await page.request.delete(url, { headers: origin }));
	const asking = page.getByRole('dialog', { name: 'End this split?' });
	await asking.getByRole('button', { name: 'End split' }).click();
	await expect(asking.getByRole('alert')).toHaveText(message);
	await expect(split).toHaveCount(0);

	await shownSplit();
	await menuItem(page, 'Paid from');
	const from = page.getByRole('dialog', { name: 'Paid from' });
	await ok(await page.request.delete(url, { headers: origin }));
	await from.getByRole('button', { name: 'Save' }).click();
	await expect(from.getByText(message)).toBeVisible();
	await expect(split).toHaveCount(0);
});

test('Split this bill from a transaction says why it cannot', async ({ page }, info) => {
	const t = await twoBills(page, info, 'Split why');
	await page.goto(`/bills/${t.beta.id}?open=split`);
	const main = page.getByRole('main');
	await expect(main.getByRole('alert')).toContainText('splits this bill already.');
	await expect(page).toHaveURL(new RegExp(`/bills/${t.beta.id}$`));

	// The server says no for one that no group can take, such as one in another currency.
	await page.context().route(/\/api\/v1\/bills\/\d+$/, async (route) => {
		const response = await route.fetch();
		const json = (await response.json()) as { can: { split: boolean } };
		json.can.split = false;
		await route.fulfill({ response, json });
	});
	await page.goto(`/bills/${t.alpha.id}?open=split`);
	await expect(main.getByRole('alert')).toHaveText('You cannot split this bill.');
});

test('a loan payment offers Split this bill, a card payment never', async ({ page }, info) => {
	const name = await signInNew(page, info, 'Payment split');
	const today = await todayOf(page.request);
	await ownGroup(page.request, name);
	const cash = await addCash(page.request, 'Paying cash', addDays(today, -20));
	const loan = await addLoan(page.request, 'Van loan', today);
	const card = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Store card',
				kind: 'card',
				startingBalanceCents: -50000,
				startingOn: addDays(today, -30)
			}
		})
	);
	const pay = async (description: string, amountCents: number, targetAccountId: number) => {
		const t = await ok<{ id: number }>(
			await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
				headers: origin,
				data: { postedOn: today, amountCents, description }
			})
		);
		const linked = await page.request.post(`/api/v1/transactions/${t.id}/links`, {
			headers: origin,
			data: { kind: 'payment', targetAccountId }
		});
		expect(linked.ok(), await linked.text()).toBe(true);
	};
	await pay('LOAN OFFICE', -9000, loan.id);
	await pay('CARD OFFICE', -2000, card.id);
	await page.goto(`/accounts/${cash.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const paid = await openRow(list, 'CARD OFFICE');
	await expect(paid.getByRole('region', { name: 'Comments' })).toBeVisible();
	await expect(paid.getByRole('button', { name: 'Split this bill' })).toHaveCount(0);
	await rowAction(list, 'LOAN OFFICE', 'Split this bill');
	await expect(page.getByRole('heading', { name: 'Van loan', level: 1 })).toBeVisible();
	await expect(page.getByRole('dialog', { name: 'Split this bill' })).toBeVisible();
});

test('a bill on the finance day opens at its due date', async ({ page }, info) => {
	await signInNew(page, info, 'Finance day bill');
	const today = await todayOf(page.request);
	const cash = await addCash(page.request, 'Bill cash', addDays(today, -20));
	const days = await page.request.put('/api/v1/me/finance-days', {
		headers: origin,
		data: { days: [Number(addDays(today, -2).slice(8))] }
	});
	expect(days.ok()).toBe(true);
	const bill = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name: 'Storage',
				expectedCents: 4000,
				firstOn: addDays(today, 1),
				repeat: 'monthly',
				paidFromAccountId: cash.id
			}
		})
	);
	// Moved, its row shows another day than the one that names it.
	const moved = await page.request.patch(`/api/v1/bills/${bill.id}/dues/${addDays(today, 1)}`, {
		headers: origin,
		data: { dueOn: addDays(today, 3) }
	});
	expect(moved.ok(), await moved.text()).toBe(true);
	await page.goto('/finance-day');
	await expect(page.getByRole('main').getByRole('link', { name: 'Storage' })).toHaveAttribute(
		'href',
		`/bills/${bill.id}?due=${addDays(today, 1)}`
	);
});

test('popups on an account share a title size and the side of their buttons', async ({
	page
}, info) => {
	const name = await signInNew(page, info, 'Popup titles');
	const today = await todayOf(page.request);
	await ownGroup(page.request, name);
	const cash = await addCash(page.request, 'Title cash', addDays(today, -5));
	await ok(
		await page.request.post(`/api/v1/accounts/${cash.id}/entries`, {
			headers: origin,
			data: { postedOn: today, amountCents: -1500, description: 'CORNER SHOP' }
		})
	);
	await page.goto(`/accounts/${cash.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const sizeOf = (title: string) =>
		page
			.getByRole('heading', { name: title, exact: true })
			.evaluate((e) => getComputedStyle(e).fontSize);
	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const size = await sizeOf('Add a transaction');
	await page.keyboard.press('Escape');
	await rowAction(list, 'CORNER SHOP', 'Make a bill');
	await expect(page.getByRole('dialog', { name: 'Make a bill' })).toBeVisible();
	expect(await sizeOf('Make a bill')).toBe(size);
	await page.keyboard.press('Escape');
	await transactionRow(list, 'CORNER SHOP')
		.getByRole('button', { name: 'Split this transaction' })
		.click();
	expect(await sizeOf('Split this transaction')).toBe(size);
	// The buttons end where the form does.
	const form = page.getByRole('dialog', { name: 'Split this transaction' }).locator('form');
	const save = (await form.getByRole('button', { name: 'Save' }).boundingBox())!;
	const box = (await form.boundingBox())!;
	expect(Math.abs(box.x + box.width - save.x - save.width)).toBeLessThan(2);
});
