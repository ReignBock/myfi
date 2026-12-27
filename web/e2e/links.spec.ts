import type { APIRequestContext, Browser, BrowserContext, Page, TestInfo } from '@playwright/test';
import { expect, test } from './fixtures';
import {
	longDay,
	openRow,
	rowAction,
	rowBelow,
	signIn,
	signInNew,
	transactionRow
} from './helpers';
import { ok, origin } from './seed';

// Each test signs in as an owner of its own, named for the test, the project
// and the retry, so suggestions and auto-confirm streaks never meet another
// test's. The owner makes a group with Casey and keeps a manual checking
// account: a manually added transaction gets suggestions just as a synced one
// does after a sync.

const opened: BrowserContext[] = [];
test.afterEach(async () => {
	await Promise.all(opened.splice(0).map((c) => c.close()));
});

type Family = {
	ownerId: number;
	caseyId: number;
	groupId: number;
	groupName: string;
	billTypeId: number;
	today: string;
	casey: Page;
};

/** Signs in a new owner on page and Casey on a second context, in a group of the two. */
async function family(page: Page, browser: Browser, info: TestInfo, name: string): Promise<Family> {
	const context = await browser.newContext();
	opened.push(context);
	const casey = await context.newPage();
	await signIn(casey, 'Casey');
	const caseyMe = await ok<{ person: { id: number } }>(await casey.request.get('/api/v1/me'));

	const owner = await signInNew(page, info, name);
	const me = await ok<{ person: { id: number }; today: string }>(
		await page.request.get('/api/v1/me')
	);
	const group = await ok<{ id: number }>(
		await page.request.post('/api/v1/groups', { headers: origin, data: { name: owner } })
	);
	await ok(
		await page.request.post(`/api/v1/groups/${group.id}/members`, {
			headers: origin,
			data: { personId: caseyMe.person.id }
		})
	);
	const type = await ok<{ id: number }>(
		await page.request.post(`/api/v1/groups/${group.id}/bill-types`, {
			headers: origin,
			data: {
				name: 'Household',
				portions: [
					{ personId: me.person.id, bp: 5000 },
					{ personId: caseyMe.person.id, bp: 5000 }
				]
			}
		})
	);
	return {
		ownerId: me.person.id,
		caseyId: caseyMe.person.id,
		groupId: group.id,
		groupName: owner,
		billTypeId: type.id,
		today: me.today,
		casey
	};
}

/** "2026-12-14" moved by days. */
function addDays(d: string, days: number): string {
	const t = new Date(`${d}T00:00:00Z`);
	t.setUTCDate(t.getUTCDate() + days);
	return t.toISOString().slice(0, 10);
}

async function manualAccount(
	request: APIRequestContext,
	name: string,
	kind: string,
	startingBalanceCents: number,
	startingOn: string
): Promise<{ id: number }> {
	return ok(
		await request.post('/api/v1/accounts', {
			headers: origin,
			data: { name, kind, startingBalanceCents, startingOn }
		})
	);
}

async function entry(
	request: APIRequestContext,
	accountId: number,
	postedOn: string,
	amountCents: number,
	description: string
): Promise<{ id: number }> {
	return ok(
		await request.post(`/api/v1/accounts/${accountId}/entries`, {
			headers: origin,
			data: { postedOn, amountCents, description }
		})
	);
}

/** A monthly City Electric bill of 120 dollars on day 1, from a month on. */
async function electric(page: Page, f: Family, startMonth: string): Promise<{ id: number }> {
	return ok(
		await page.request.post(`/api/v1/groups/${f.groupId}/recurring-bills`, {
			headers: origin,
			data: {
				billTypeId: f.billTypeId,
				payee: 'City Electric',
				payerId: f.ownerId,
				expectedCents: 12000,
				dayOfMonth: 1,
				startMonth
			}
		})
	);
}

/** The group's bill for a payee in a month. */
async function billIn(
	request: APIRequestContext,
	f: Family,
	month: string,
	payee: string
): Promise<{ id: number; month: string }> {
	const view = await ok<{ bills: { id: number; payee: string; month: string }[] }>(
		await request.get(`/api/v1/groups/${f.groupId}/months/${month}`)
	);
	const bill = view.bills.find((b) => b.payee === payee);
	expect(bill, `no ${payee} bill in ${month}`).toBeTruthy();
	return bill!;
}

/** The entry of a group's month, which goes on to its bill when it has one. */
function billPath(f: Family, bill: { id: number; month: string }): string {
	return `/splits/entries/${bill.id}?group=${f.groupId}&month=${bill.month}`;
}

test('accept a bill suggestion', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'Accept');
	const month = f.today.slice(0, 7);
	await electric(page, f, month);
	const checking = await manualAccount(
		page.request,
		'Links checking',
		'checking',
		300000,
		addDays(f.today, -100)
	);
	await entry(page.request, checking.id, `${month}-01`, -12000, 'CITY ELECTRIC');

	// The account says so after its figures; Review opens the suggestions.
	await page.goto(`/accounts/${checking.id}`);
	await expect(page.getByText('1 suggestion waiting', { exact: true })).toBeVisible();
	// The open row asks the same question, and the bill's name opens the bill.
	await page.getByRole('button', { name: /^Details for CITY ELECTRIC/ }).click();
	await expect(page.getByRole('link', { name: 'City Electric', exact: true })).toHaveAttribute(
		'href',
		/^\/bills\/\d+$/
	);
	await page.getByRole('button', { name: 'Review', exact: true }).click();
	await page.waitForURL((u) => u.pathname === '/suggestions');

	// The overview counts it as a warning and opens the suggestions.
	await page.goto('/overview');
	const card = page.getByRole('region', { name: 'Suggestions' });
	const desktop = info.project.name.startsWith('desktop');
	const nav = page.getByRole('navigation', { name: 'Main' });
	if (desktop) {
		// The number waiting shows beside Overview, then beside All Suggestions
		// once Overview's arrow is open. From the 2nd the bill is overdue too.
		const waiting = f.today.endsWith('-01') ? '1 waiting' : '2 waiting, 1 alert';
		await expect(
			nav.getByRole('link', { name: `Overview, ${waiting}`, exact: true })
		).toBeVisible();
		await nav.getByRole('button', { name: 'Overview links' }).click();
		await expect(nav.getByRole('link', { name: 'Overview', exact: true })).toBeVisible();
		await expect(
			nav.getByRole('link', { name: `All Suggestions, ${waiting}`, exact: true })
		).toBeVisible();
	}
	await card.getByRole('link', { name: 'Review', exact: true }).click();
	await page.waitForURL((u) => u.pathname === '/suggestions');
	if (desktop) {
		await expect(nav.getByRole('link', { name: /^All Suggestions/ })).toHaveAttribute(
			'aria-current',
			'page'
		);
		await expect(nav.getByRole('link', { name: 'Overview', exact: true })).not.toHaveAttribute(
			'aria-current'
		);
	}

	// The row shows the transaction on the left and the bill on the right.
	const item = page.getByRole('row', { name: 'Is this your City Electric bill?' });
	const tx = item.getByRole('cell').first();
	await expect(tx.getByText('CITY ELECTRIC')).toBeVisible();
	await expect(tx.getByText('Links checking')).toBeVisible();
	await expect(item.getByText('-$120', { exact: true })).toBeVisible();
	// The bill's name opens the bill.
	await item.getByRole('link', { name: 'City Electric', exact: true }).click();
	await page.waitForURL((u) => /^\/bills\/\d+$/.test(u.pathname));
	await expect(page.getByRole('heading', { name: 'City Electric' })).toBeVisible();
	await page.goBack();
	await expect(item.getByText(f.groupName, { exact: false })).toBeVisible();
	await expect(item.getByText('Total $120', { exact: true })).toBeVisible();
	await expect(item.getByText('Your share $60', { exact: true })).toBeVisible();
	await expect(item.getByText('Same amount, same day', { exact: true })).toBeVisible();
	await item.getByRole('button', { name: 'Accept Bill: City Electric', exact: true }).click();
	await expect(item).toHaveCount(0);
	await expect(page.getByText('No suggestions waiting.')).toBeVisible();
	if (desktop) {
		// Nothing waits now, so no number.
		await expect(nav.getByRole('link', { name: 'All Suggestions', exact: true })).toBeVisible();
	}
	// One accepted suggestion is not yet a streak worth offering auto-confirm.
	await expect(page.getByRole('button', { name: 'Turn on' })).toHaveCount(0);

	// With none left, the overview's button stays, greyed out.
	await page.goto('/overview');
	await expect(card.getByRole('button', { name: 'Review', exact: true })).toBeDisabled();

	// The bill shows the transaction and its account, and keeps its amount.
	const bill = await billIn(page.request, f, month, 'City Electric');
	await page.goto(billPath(f, bill));
	await page.waitForURL((u) => /^\/bills\/\d+$/.test(u.pathname));
	const payments = page.getByRole('region', { name: 'Payments' });
	const due = longDay(`${month}-01`);
	await expect(transactionRow(payments, due)).toContainText('$120');
	const links = (await openRow(payments, due)).getByRole('list', { name: 'Transactions' });
	await expect(links).toContainText('CITY ELECTRIC');
	await expect(links.getByText('Links checking')).toBeVisible();
	await expect(links.getByRole('button', { name: /^Unlink/ })).toBeVisible();
	// A linked transaction holds the amount, so the form has none to type.
	await rowAction(payments, due, 'Edit');
	await expect(page.getByLabel('Expected amount')).toBeVisible();
	await expect(page.getByLabel('Actual amount')).toHaveCount(0);
	// One accepted suggestion does not offer the bill's switch.
	await page.getByRole('button', { name: 'Bill menu' }).click();
	const menu = page.getByRole('dialog', { name: 'Bill menu' });
	await expect(menu.getByRole('button', { name: 'History' })).toBeVisible();
	await expect(menu.getByRole('button', { name: 'Auto-confirm' })).toHaveCount(0);

	// Casey sees the transaction on the bill, with no way into the account.
	await f.casey.goto(billPath(f, bill));
	await f.casey.waitForURL((u) => /^\/bills\/\d+$/.test(u.pathname));
	const caseyPayments = f.casey.getByRole('region', { name: 'Payments' });
	const caseyLinks = (await openRow(caseyPayments, due)).getByRole('list', {
		name: 'Transactions'
	});
	await expect(caseyLinks.getByText('CITY ELECTRIC')).toBeVisible();
	await expect(caseyLinks.getByText('Links checking')).toBeVisible();
	await expect(caseyLinks.getByRole('link')).toHaveCount(0);
	await expect(caseyLinks.getByRole('button')).toHaveCount(0);
	await f.casey.goto(`/accounts/${checking.id}`);
	await expect(f.casey.getByText('This account is not here.', { exact: false })).toBeVisible();
});

/**
 * A checking account and a card owing 500 dollars, due in three days, so
 * payments from checking that name the card are suggested for it.
 */
async function cardWithDue(
	page: Page,
	today: string,
	prefix: string
): Promise<{ checking: { id: number }; card: { id: number } }> {
	const start = addDays(today, -40);
	const checking = await manualAccount(
		page.request,
		`${prefix} checking`,
		'checking',
		300000,
		start
	);
	const card = await manualAccount(page.request, 'Rewards Card', 'card', -50000, start);
	const dueDay = Number(addDays(today, 3).slice(8));
	const details = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay, rateBp: 0, minPaymentCents: 3500 }
	});
	expect(details.ok(), await details.text()).toBe(true);
	return { checking, card };
}

test('auto-confirm offered after three', async ({ page }, info) => {
	await signInNew(page, info, 'Auto offer');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const { checking, card } = await cardWithDue(page, today, 'Offer');
	const names = ['REWARDS CARD PAYMENT A', 'REWARDS CARD PAYMENT B', 'REWARDS CARD PAYMENT C'];
	for (const name of names) await entry(page.request, checking.id, today, -1000, name);

	await page.goto('/suggestions');
	for (let i = 0; i < 3; i++) {
		const item = page
			.getByRole('row', { name: 'Is this a payment to Rewards Card?' })
			.filter({ hasText: names[i] });
		// The card is due in three days.
		await expect(item.getByText(/, 3 days apart$/)).toBeVisible();
		await item.getByRole('button', { name: 'Accept Payment to Rewards Card', exact: true }).click();
		if (i < 2) {
			await expect(item).toHaveCount(0);
			await expect(page.getByRole('button', { name: 'Turn on' })).toHaveCount(0);
		}
	}

	// The third in a row offers the switch in place, with what it does.
	const offer = page.getByRole('region', { name: 'Link Rewards Card automatically?' });
	await expect(offer).toBeVisible();
	await expect(
		offer.getByText(
			'From now on, a matching transaction from an account you can edit links to Rewards Card without asking.'
		)
	).toBeVisible();
	await offer.getByRole('button', { name: 'Not now' }).click();
	await expect(offer).toHaveCount(0);

	// After Not now, the card's screen still offers the switch.
	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const auto = page
		.getByRole('dialog', { name: 'Account Settings' })
		.getByRole('region', { name: 'Auto-confirm' });
	await expect(auto.getByText(/^Off\./)).toBeVisible();
	await auto.getByRole('button', { name: 'Turn on' }).click();
	await expect(auto.getByText(/^On\./)).toBeVisible();
	const sw = await ok<{ on: boolean }>(
		await page.request.get(`/api/v1/auto-confirm/account/${card.id}`)
	);
	expect(sw.on).toBe(true);

	// Turning it off is always allowed, and the switch stays offered.
	await auto.getByRole('button', { name: 'Turn off' }).click();
	await expect(auto.getByText(/^Off\./)).toBeVisible();
	await expect(auto.getByRole('button', { name: 'Turn on' })).toBeVisible();
	const off = await ok<{ on: boolean }>(
		await page.request.get(`/api/v1/auto-confirm/account/${card.id}`)
	);
	expect(off.on).toBe(false);

	// The checking account takes no payments, so it has no switch.
	await page.goto(`/accounts/${checking.id}`);
	await expect(page.getByRole('heading', { name: 'Transactions' })).toBeVisible();
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings', exact: true }).click();
	const settings = page.getByRole('dialog', { name: 'Account Settings' });
	await expect(settings.getByLabel('Name in myFi')).toBeVisible();
	await expect(page.getByRole('region', { name: 'Auto-confirm' })).toHaveCount(0);
});

test('undo an automatic link', async ({ page }, info) => {
	await signInNew(page, info, 'Undo auto');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const { checking, card } = await cardWithDue(page, today, 'Undo');

	// Three accepted in a row, then the switch on.
	for (let i = 0; i < 3; i++) {
		const t = await entry(page.request, checking.id, today, -1000, 'REWARDS CARD PAYMENT');
		const list = await ok<{ id: number; transactionId: number; targetId: number }[]>(
			await page.request.get('/api/v1/suggestions')
		);
		const s = list.find((x) => x.transactionId === t.id && x.targetId === card.id);
		expect(s, `no suggestion for payment ${i + 1}`).toBeTruthy();
		const accepted = await page.request.post(`/api/v1/suggestions/${s!.id}/accept`, {
			headers: origin
		});
		expect(accepted.status(), await accepted.text()).toBe(204);
	}
	const on = await page.request.put(`/api/v1/auto-confirm/account/${card.id}`, {
		headers: origin,
		data: { on: true }
	});
	expect(on.ok(), await on.text()).toBe(true);

	// The next payment with the same description links by itself.
	const auto = await entry(page.request, checking.id, today, -1234, 'REWARDS CARD PAYMENT');

	await page.goto(`/accounts/${checking.id}`);
	// Four payments share the description; the automatic one is -$12.34.
	const transactions = page.getByRole('region', { name: 'Transactions' });
	const row = transactionRow(transactions, 'REWARDS CARD PAYMENT').filter({ hasText: '-$12.34' });
	// Its own line says what it is linked as; the name shows when it opens.
	await expect(row.getByText('Payment', { exact: true })).toBeVisible();
	await expect(row.getByText('Automatic', { exact: true })).toBeVisible();
	await expect(row.getByText('Rewards Card', { exact: true })).toHaveCount(0);
	await row.getByRole('button', { name: /^Details for/ }).click();
	const below = rowBelow(row);
	const line = below.getByRole('term').filter({ hasText: 'Linked to' });
	await expect(line).toBeVisible();
	const link = below.getByRole('definition').filter({ hasText: /^Rewards Card/ });
	await expect(link).toBeVisible();
	// Undo link sits on that line, and Link is not among the actions.
	const actions = below.getByRole('group', { name: 'Actions' });
	await expect(actions.getByRole('button', { name: 'Link', exact: true })).toHaveCount(0);
	await expect(actions.getByRole('button', { name: /^Undo link/ })).toHaveCount(0);
	await link.getByRole('button', { name: /^Undo link/ }).click();
	await expect(transactions.getByText('Automatic')).toHaveCount(0);
	await expect(link).toHaveCount(0);
	await expect(actions.getByRole('button', { name: 'Link', exact: true })).toBeVisible();

	// Undoing returns it to the suggestions.
	await page.goto('/suggestions');
	const back = page
		.getByRole('row', { name: 'Is this a payment to Rewards Card?' })
		.filter({ hasText: '-$12.34' });
	await expect(back).toBeVisible();
	const list = await ok<{ transactionId: number }[]>(await page.request.get('/api/v1/suggestions'));
	expect(list.some((x) => x.transactionId === auto.id)).toBe(true);
});

test('link a card payment', async ({ page }, info) => {
	await signInNew(page, info, 'Link payment');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const checking = await manualAccount(
		page.request,
		'Paying checking',
		'checking',
		300000,
		addDays(today, -40)
	);
	const card = await manualAccount(page.request, 'Paid card', 'card', -50000, addDays(today, -40));
	const details = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay: 15, rateBp: 0, minPaymentCents: 3500 }
	});
	expect(details.ok(), await details.text()).toBe(true);
	const due = await ok<{ amountCents: number; covered: boolean }[]>(
		await page.request.get(`/api/v1/accounts/${card.id}/due`)
	);
	expect(due.length).toBeGreaterThan(0);
	const owed = due.filter((d) => !d.covered).reduce((sum, d) => sum + d.amountCents, 0);
	expect(owed).toBeGreaterThan(0);
	await entry(page.request, checking.id, today, -owed, 'ONLINE TRANSFER OUT');

	await page.goto(`/accounts/${checking.id}`);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	await rowAction(transactions, 'ONLINE TRANSFER OUT', 'Link');
	const below = rowBelow(transactionRow(transactions, 'ONLINE TRANSFER OUT'));
	await below.getByLabel('A payment to a card, loan or promotion').check();
	await below.getByLabel('Account').selectOption({ label: 'Paid card' });
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(below.getByRole('definition').filter({ hasText: /^Paid card/ })).toBeVisible();
	await expect(
		transactionRow(transactions, 'ONLINE TRANSFER OUT').getByText('Payment', { exact: true })
	).toBeVisible();
	// The paying row names the account it paid.
	await expect(
		transactionRow(transactions, 'ONLINE TRANSFER OUT').getByText('To Paid card', { exact: true })
	).toBeVisible();

	await page.goto(`/accounts/${card.id}?tab=due`);
	const items = page
		.getByRole('region', { name: 'Amounts due' })
		.getByRole('row')
		.filter({ has: page.getByRole('link', { name: /^Due / }) });
	await expect(items.first()).toBeVisible();
	for (const item of await items.all()) {
		await expect(item.getByText('Covered', { exact: true })).toBeVisible();
	}

	// The same payment entered on the card pairs with it. Unlinking it there
	// removes the payment link too.
	await page.goto(`/accounts/${card.id}`);
	// Linked, the payment shows on the manual card as a row from checking.
	await expect(
		transactions
			.getByRole('row')
			.filter({ hasText: 'ONLINE TRANSFER OUT' })
			.getByText('From Paying checking')
	).toBeVisible();
	await entry(page.request, card.id, today, owed, 'PAYMENT THANK YOU');
	await page.goto(`/accounts/${card.id}`);
	// Paired with the card's own entry, it counts once: only that entry shows.
	await expect(transactionRow(transactions, 'PAYMENT THANK YOU')).toBeVisible();
	await expect(transactions.getByText('ONLINE TRANSFER OUT')).toHaveCount(0);
	const paid = await openRow(transactions, 'PAYMENT THANK YOU');
	const pair = paid.getByRole('definition').filter({ hasText: /^Paying checking/ });
	await expect(pair).toBeVisible();
	await pair.getByRole('button', { name: /^Unlink/ }).click();
	await expect(pair).toHaveCount(0);
	await expect(transactions.getByText('ONLINE TRANSFER OUT')).toHaveCount(0);
	await page.goto(`/accounts/${checking.id}`);
	await expect(transactionRow(transactions, 'ONLINE TRANSFER OUT')).toBeVisible();
	await expect(transactions.getByText('Payment to Paid card')).toHaveCount(0);
});

test('create a bill from a transaction', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'New bill');
	const checking = await manualAccount(
		page.request,
		'Bill checking',
		'checking',
		300000,
		addDays(f.today, -30)
	);
	const posted = addDays(f.today, -2);
	await entry(page.request, checking.id, posted, -4567, 'HARDWARE STORE');

	await page.goto(`/accounts/${checking.id}`);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	await rowAction(transactions, 'HARDWARE STORE', 'Link');
	const below = rowBelow(transactionRow(transactions, 'HARDWARE STORE'));
	await below.getByLabel('A new shared bill').check();
	await below.getByLabel('Group').selectOption({ label: f.groupName });
	await expect(below.getByLabel('Amount')).toHaveValue('45.67');
	await expect(below.getByLabel('Amount')).not.toBeEditable();
	await expect(below.getByLabel('Payee')).toHaveValue('HARDWARE STORE');
	await expect(below.getByLabel('Date')).toHaveValue(posted);
	await below.getByLabel('Payee').fill('Hardware Store');
	await below.getByRole('button', { name: 'Save' }).click();
	await expect(below.getByRole('definition').filter({ hasText: /^Hardware Store/ })).toBeVisible();

	// The bill holds the transaction, and Casey sees it.
	const bill = await billIn(page.request, f, posted.slice(0, 7), 'Hardware Store');
	await f.casey.goto(billPath(f, bill));
	const links = f.casey.getByRole('region', { name: 'Transactions' });
	await expect(links.getByText('HARDWARE STORE')).toBeVisible();
	await expect(links.getByText('Bill checking')).toBeVisible();
	await expect(f.casey.getByLabel('Actual amount').or(f.casey.getByLabel('Amount'))).toHaveValue(
		'45.67'
	);
});

test('split a transaction from its row', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'Quick split');
	const start = addDays(f.today, -30);
	const checking = await manualAccount(page.request, 'Split checking', 'checking', 300000, start);
	const posted = addDays(f.today, -2);
	await entry(page.request, checking.id, posted, -4567, 'HARDWARE STORE');
	await entry(page.request, checking.id, posted, -1250, 'HARDWARE EXTRA');
	await entry(page.request, checking.id, posted, 9900, 'REFUND');

	await page.goto(`/accounts/${checking.id}`);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	const split = (name: string) =>
		transactionRow(transactions, name).getByRole('button', { name: 'Split this transaction' });
	await expect(split('HARDWARE STORE')).toBeVisible();
	// Money in is never split.
	await expect(split('REFUND')).toHaveCount(0);

	// A new bill, filled in from the transaction.
	await split('HARDWARE STORE').click();
	const popup = page.getByRole('dialog', { name: 'Split this transaction' });
	await expect(popup.getByLabel('New bill')).toBeChecked();
	await popup.getByLabel('Group').selectOption({ label: f.groupName });
	await expect(popup.getByLabel('Amount')).toHaveValue('45.67');
	await expect(popup.getByLabel('Date')).toHaveValue(posted);
	await popup.getByLabel('Payee').fill('Hardware Store');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await expect(transactionRow(transactions, 'HARDWARE STORE')).toContainText('Bill');
	await expect(split('HARDWARE STORE')).toHaveCount(0);

	// The second goes on a bill that is already there. The one made from the
	// first transaction is not on offer: it takes no other.
	const made = await billIn(page.request, f, posted.slice(0, 7), 'Hardware Store');
	const tools = await ok<{ id: number }>(
		await page.request.post(`/api/v1/groups/${f.groupId}/bills`, {
			headers: origin,
			data: {
				billTypeId: f.billTypeId,
				payee: 'Tools',
				payerId: f.ownerId,
				date: posted,
				actualCents: 1000
			}
		})
	);
	await split('HARDWARE EXTRA').click();
	await popup.getByLabel('Existing bill').check();
	const choice = popup.getByLabel('Bill', { exact: true });
	await expect(choice.getByRole('option', { name: /Hardware Store/ })).toHaveCount(0);
	await choice.selectOption(String(tools.id));
	await popup.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(popup).toBeHidden();
	await expect(split('HARDWARE EXTRA')).toHaveCount(0);
	await page.goto(billPath(f, { ...made, id: tools.id }));
	await page.waitForURL((u) => /^\/bills\/\d+$/.test(u.pathname));
	await expect(
		transactionRow(page.getByRole('region', { name: 'Payments' }), longDay(posted))
	).toContainText('$12.50');

	// Without its transaction the first bill is gone.
	await page.goto(billPath(f, made));
	const links = page.getByRole('region', { name: 'Transactions' });
	await links.getByRole('button', { name: 'Unlink' }).click();
	await expect(page).toHaveURL(/\/splits\?/);
	const view = await ok<{ bills: { payee: string }[] }>(
		await page.request.get(`/api/v1/groups/${f.groupId}/months/${posted.slice(0, 7)}`)
	);
	expect(view.bills.map((b) => b.payee)).toEqual(['Tools']);
});
