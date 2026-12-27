import type { APIRequestContext, Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { longDay, openRow, rowAction, signInNew, transactionRow } from './helpers';
import { closeSeeds, monthName, ok, origin, seedGroup } from './seed';

// Each test signs in as someone new or makes a group of its own, so no list
// holds another test's bills.
test.afterEach(closeSeeds);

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

async function addOwn(request: APIRequestContext, name: string, cents: number, firstOn: string) {
	const made = await ok<{ id: number }>(
		await request.post('/api/v1/bills', {
			headers: origin,
			data: { name, expectedCents: cents, firstOn, repeat: 'monthly' }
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
	await page.getByLabel('Paid from').selectOption({ label: 'Household cash' });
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
	await page.getByRole('button', { name: 'Show 1' }).click();
	await expect(billRow(page, 'Gym')).toContainText('Stopped');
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
	await page.goto(`/bills/${bill.id}`);
	await page.getByRole('button', { name: 'Split this bill' }).click();
	const popup = page.getByRole('dialog', { name: 'Split this bill' });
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
	await expect(page).toHaveURL(new RegExp(`/bills/${bill.id}$`));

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
});

test('someone with no accounts adds a paid shared bill in one form', async ({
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
		await expect(p.getByLabel('Paid from')).toHaveCount(0);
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
		await from.getByLabel('Paid from').selectOption({ label: 'Van cash' });
		await from.getByRole('button', { name: 'Save' }).click();
		await expect(from).toBeHidden();
		await expect(p.getByRole('link', { name: 'Paid from Van cash' })).toBeVisible();

		// Jordan sees the payment, with no way into the account.
		await page.goto(`/bills/${bill.id}`);
		await expect(page.getByRole('heading', { name: 'Van loan', level: 1 })).toBeVisible();
		await expect(page.getByRole('link', { name: 'Open the account' })).toHaveCount(0);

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
