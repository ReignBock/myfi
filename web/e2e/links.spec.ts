import type { APIRequestContext, Browser, BrowserContext, Page, TestInfo } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import {
	follow,
	hold,
	longDay,
	openRow,
	readyToHold,
	rowAction,
	rowBelow,
	signIn,
	signInNew,
	transactionRow
} from './helpers';
import { addMonthlyBill, ok, origin } from './seed';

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
function electric(page: Page, f: Family, startMonth: string): Promise<{ id: number }> {
	return addMonthlyBill(page.request, f, 'City Electric', f.ownerId, 12000, startMonth);
}

test('accept a bill suggestion', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'Accept');
	const month = f.today.slice(0, 7);
	const bill = await electric(page, f, month);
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
		`/bills/${bill.id}?due=${month}-01`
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
	await page.goto(`/bills/${bill.id}`);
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
	await f.casey.goto(`/bills/${bill.id}`);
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

test('a list with a part missing is no all-clear', async ({ page }, info) => {
	await signInNew(page, info, 'Incomplete');
	let incomplete = true;
	await page.context().route('**/api/v1/attention', async (route) => {
		const response = await route.fetch();
		await route.fulfill({ response, json: { ...(await response.json()), incomplete } });
	});
	await page.context().route(/\/api\/v1\/overview\b/, async (route) => {
		const response = await route.fetch();
		const json = { ...(await response.json()), attentionIncomplete: incomplete };
		await route.fulfill({ response, json });
	});
	const missing = page.getByText('Some suggestions could not be loaded.');
	for (const [path, clear] of [
		['/suggestions', 'No suggestions waiting.'],
		['/overview', 'No warnings']
	] as const) {
		incomplete = true;
		await page.goto(path);
		await expect(missing).toBeVisible();
		await expect(page.getByText(clear, { exact: true })).toHaveCount(0);
		incomplete = false;
		await page.getByRole('button', { name: 'Try again' }).click();
		await expect(page.getByText(clear, { exact: true })).toBeVisible();
		await expect(missing).toHaveCount(0);
	}

	// With something to review, Overview says both.
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const { checking } = await cardWithDue(page, today, 'Incomplete');
	await entry(page.request, checking.id, today, -1000, 'REWARDS CARD PAYMENT');
	incomplete = true;
	await page.goto('/overview');
	const line = page.getByRole('region', { name: 'Suggestions' });
	await expect(line.getByText(/^\d+ warnings?$/)).toBeVisible();
	await expect(line.getByRole('link', { name: 'Review' })).toBeVisible();
	await expect(missing).toBeVisible();
	incomplete = false;
	await line.getByRole('button', { name: 'Try again' }).click();
	await expect(line.getByText(/^\d+ warnings?$/)).toBeVisible();
	await expect(missing).toHaveCount(0);
});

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
			// The last row took the focused button with it, so the heading gets the focus.
			await expect(page.getByRole('heading', { name: 'Warnings' })).toBeFocused();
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
	await expect(page.getByRole('heading', { level: 1, name: 'Suggestions' })).toBeFocused();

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

test('link a payment to a card in another currency', async ({ page }, info) => {
	await signInNew(page, info, 'Link abroad');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const since = addDays(today, -40);
	const checking = await manualAccount(page.request, 'Paying checking', 'checking', 300000, since);
	await manualAccount(page.request, 'Lisbon card', 'card', -50000, since);
	await manualAccount(page.request, 'Leeds card', 'card', -50000, since);
	const travel = await manualAccount(page.request, 'Travel savings', 'savings', 50000, since);
	await entry(page.request, travel.id, today, 5400, 'FROM CHECKING');
	await entry(page.request, checking.id, today, -5400, 'CARD PAYMENT');
	// The bank sets an account's currency, so the answers are changed here.
	const currencies: Record<string, string> = {
		'Lisbon card': 'EUR',
		'Leeds card': 'GBP',
		'Travel savings': 'EUR'
	};
	await page.context().route(/\/api\/v1\/accounts$/, async (route) => {
		const response = await route.fetch();
		const got = (await response.json()) as { name: string }[];
		await route.fulfill({
			response,
			json: got.map((a) => ({ ...a, currency: currencies[a.name] ?? 'USD' }))
		});
	});

	await page.goto(`/accounts/${checking.id}`);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	await rowAction(transactions, 'CARD PAYMENT', 'Link');
	const below = rowBelow(transactionRow(transactions, 'CARD PAYMENT'));
	await below.getByLabel('A payment to a card, loan or promotion').check();
	await below.getByLabel('Account').selectOption({ label: 'Lisbon card' });
	const amount = below.getByLabel('Amount that arrived');
	await expect(below).toContainText('EUR');
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(amount).toHaveAttribute('aria-invalid', 'true');
	// What arrived in euros says nothing about pounds.
	await amount.fill('54');
	await below.getByLabel('Account').selectOption({ label: 'Leeds card' });
	await expect(below).toContainText('GBP');
	await expect(amount).toHaveValue('');
	await below.getByLabel('Account').selectOption({ label: 'Lisbon card' });

	// Money in that only another currency has is a guess, so the person chooses it.
	await below.getByLabel('A transfer').check();
	const match = below.getByLabel('Matching transaction');
	await expect(match.locator('option:checked')).toHaveText('Choose a transaction');
	const submit = below.getByRole('button', { name: 'Link', exact: true });
	await expect(submit).toBeDisabled();
	await match.selectOption({ index: 1 });
	await expect(submit).toBeEnabled();

	await below.getByLabel('A payment to a card, loan or promotion').check();
	await amount.fill('54');
	const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/links'));
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	expect((await sent).postDataJSON()).toMatchObject({ kind: 'payment', arrivedCents: 5400 });
	await expect(below.getByRole('definition').filter({ hasText: /^Lisbon card/ })).toBeVisible();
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

test("say that the bank's record is a payment added manually", async ({ page }, info) => {
	await signInNew(page, info, 'Typed payment');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const token = await (await page.request.get(`${simplefinURL}/setup-token`)).text();
	const conn = await ok<{ id: number }>(
		await page.request.post('/api/v1/connections', { headers: origin, data: { setupToken: token } })
	);
	await ok(await page.request.post(`/api/v1/connections/${conn.id}/sync`, { headers: origin }));
	const loan = await manualAccount(page.request, 'Car loan', 'loan', -500000, addDays(today, -40));

	// The payment is on the loan already, added manually 5 days before the bank's.
	const accounts = await ok<{ id: number; name: string }[]>(
		await page.request.get('/api/v1/accounts?view=mine')
	);
	const checking = accounts.find((a) => a.name === 'Bills Checking')!;
	const { transactions } = await ok<{
		transactions: { id: number; postedOn: string; description: string }[];
	}>(await page.request.get(`/api/v1/accounts/${checking.id}/transactions`));
	const charge = transactions.find((t) => t.description === 'CITY UTILITIES')!;
	await entry(page.request, loan.id, addDays(charge.postedOn, -5), 4530, 'Loan payment');
	const linked = await page.request.post(`/api/v1/transactions/${charge.id}/links`, {
		headers: origin,
		data: { kind: 'payment', targetAccountId: loan.id }
	});
	expect(linked.ok(), await linked.text()).toBe(true);
	const owed = async () =>
		(await ok<{ balanceCents: number }>(await page.request.get(`/api/v1/accounts/${loan.id}`)))
			.balanceCents;

	await page.goto('/suggestions');
	const item = page.getByRole('row', { name: 'Is this the payment added manually to Car loan?' });
	await expect(item).toContainText('CITY UTILITIES');
	await expect(item).toContainText('Same amount, 5 days apart');
	await item.getByRole('button', { name: /^Accept/ }).click();
	await expect(item).toHaveCount(0);
	// The payment counts once, and stays linked.
	expect(await owed()).toBe(-495470);
	await page.goto(`/accounts/${checking.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(await openRow(list, 'CITY UTILITIES')).toContainText('Car loan');
});

test('make a bill from a transaction', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'New bill');
	const start = addDays(f.today, -30);
	const checking = await manualAccount(page.request, 'Bill checking', 'checking', 300000, start);
	const posted = addDays(f.today, -2);
	await entry(page.request, checking.id, posted, -4567, 'HARDWARE STORE');

	await page.goto(`/accounts/${checking.id}`);
	const transactions = page.getByRole('region', { name: 'Transactions' });
	await rowAction(transactions, 'HARDWARE STORE', 'Make a bill');
	// The form is filled in from the transaction, which is the first payment.
	const popup = page.getByRole('dialog', { name: 'Make a bill' });
	await expect(popup.getByLabel('Name')).toHaveValue('HARDWARE STORE');
	await expect(popup.getByLabel('Amount', { exact: true })).toHaveValue('45.67');
	await expect(popup.getByLabel('Due date')).toHaveValue(posted);
	await expect(popup.getByLabel('Repeat')).toHaveValue('monthly');
	await expect(popup.getByLabel('Paid from').locator('option:checked')).toHaveText('Bill checking');
	await expect(popup.getByLabel('Already paid')).toHaveCount(0);
	await popup.getByLabel('Name').fill('Tool club');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();

	// The row names the bill it pays, and its next due date shows as Expected.
	const row = transactionRow(transactions, 'Tool club');
	await expect(row).toContainText('Bill');
	const next = transactions.getByRole('row').filter({ hasText: 'Every month' });
	await expect(next.getByRole('link', { name: 'Tool club' })).toHaveAttribute(
		'href',
		/^\/bills\/\d+\?due=/
	);

	// Split this bill opens the bill's own split.
	await rowAction(transactions, 'Tool club', 'Split this bill');
	await page.waitForURL((u) => /^\/bills\/\d+$/.test(u.pathname) && u.search === '');
	await expect(page.getByRole('heading', { name: 'Tool club' })).toBeVisible();
	const split = page.getByRole('dialog', { name: 'Split' });
	await expect(split.getByLabel('Bill type')).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(split).toBeHidden();
	const paid = await openRow(page.getByRole('region', { name: 'Payments' }), longDay(posted));
	await expect(paid).toContainText('HARDWARE STORE');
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

	// The bank's words are the first name. The split keeps the one typed.
	await split('HARDWARE STORE').click();
	const popup = page.getByRole('dialog', { name: 'Split this transaction' });
	await expect(popup.getByLabel('Name')).toHaveValue('HARDWARE STORE');
	await popup.getByLabel('Name').fill('Shelf brackets');
	await popup.getByLabel('Comment').fill('For the hall');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await expect(transactionRow(transactions, 'HARDWARE STORE')).toContainText('Split');
	await expect(split('HARDWARE STORE')).toHaveCount(0);

	// The second pays a bill that is already there.
	const tools = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name: 'Tools',
				expectedCents: 1000,
				firstOn: posted,
				repeat: 'never',
				split: { groupId: f.groupId, billTypeId: f.billTypeId, payerId: f.ownerId }
			}
		})
	);
	await rowAction(transactions, 'HARDWARE EXTRA', 'Link');
	const picker = rowBelow(transactionRow(transactions, 'HARDWARE EXTRA'));
	await picker.getByLabel('Bill', { exact: true }).selectOption({ label: 'Tools' });
	await expect(picker.getByLabel('Due date').locator('option:checked')).toContainText('$10');
	await picker.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(split('HARDWARE EXTRA')).toHaveCount(0);
	await page.goto(`/bills/${tools.id}`);
	await expect(
		transactionRow(page.getByRole('region', { name: 'Payments' }), longDay(posted))
	).toContainText('$12.50');

	// Casey cannot open the account, so the row on Splits opens the split itself.
	const month = posted.slice(0, 7);
	const splits = `/splits?group=${f.groupId}&month=${month}`;
	await f.casey.goto(splits);
	const brackets = f.casey.getByRole('link', { name: 'Shelf brackets' }).filter({ visible: true });
	await brackets.click();
	const edit = f.casey.getByRole('dialog', { name: 'Shelf brackets' });
	await expect(edit).toContainText('HARDWARE STORE');
	await edit.getByLabel('Name').fill('Hall shelf');
	await edit.getByLabel('Comment').fill('Two of them');
	await edit.getByRole('button', { name: 'Save' }).click();
	await expect(edit).toBeHidden();
	await expect(f.casey).toHaveURL(new RegExp(`month=${month}$`));
	const row = f.casey.getByRole('row', { name: /Hall shelf/ }).filter({ visible: true });
	await expect(row).toContainText('Two of them');

	// Unlinking says that the split goes, with what was typed on it.
	await page.goto(`/accounts/${checking.id}`);
	const below = await openRow(transactions, 'HARDWARE STORE');
	await below.getByRole('button', { name: /^Unlink/ }).click();
	const ask = page.getByRole('dialog').filter({ hasText: 'its name and its comment' });
	await ask.getByRole('button', { name: 'Unlink' }).click();
	await expect(split('HARDWARE STORE')).toBeVisible();
	const view = await ok<{ bills: { name: string }[] }>(
		await page.request.get(`/api/v1/groups/${f.groupId}/months/${month}`)
	);
	expect(view.bills.map((b) => b.name)).toEqual(['Tools']);
});

test('any member removes the split of a transaction', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'Remove split');
	const start = addDays(f.today, -30);
	const cash = await manualAccount(page.request, 'Remove cash', 'checking', 50000, start);
	const spent = await entry(page.request, cash.id, f.today, -3000, 'PIZZA PLACE');
	const made = await ok<{ entryId: number }>(
		await page.request.put(`/api/v1/transactions/${spent.id}/split`, {
			headers: origin,
			data: { groupId: f.groupId, billTypeId: f.billTypeId, payerId: f.ownerId }
		})
	);
	// An address without a month finds the month.
	await f.casey.goto(`/splits?group=${f.groupId}&entry=${made.entryId}`);
	const edit = f.casey.getByRole('dialog', { name: 'PIZZA PLACE', exact: true });
	await edit.getByRole('button', { name: 'Remove' }).click();
	const ask = f.casey.getByRole('dialog', { name: /^Remove this from/ });
	await expect(ask).toContainText('PIZZA PLACE, $30, is no longer split.');
	await ask.getByRole('button', { name: 'Remove' }).click();
	await expect(edit).toBeHidden();
	await expect(f.casey).toHaveURL(new RegExp(`month=${f.today.slice(0, 7)}$`));
	await expect(f.casey.getByRole('link', { name: 'PIZZA PLACE' })).toHaveCount(0);

	// The address of a payment that is gone says so.
	await f.casey.goto(`/splits?group=${f.groupId}&entry=${made.entryId}`);
	await expect(f.casey.getByText('That bill is no longer split.')).toBeVisible();
});

type Box = { x: number; y: number; width: number; height: number };

/**
 * A bill of the owner that Casey no longer opens: its split ended, and the group kept a paid
 * due date.
 */
async function endedEntry(page: Page, f: Family, on: string, name = 'City Electric') {
	const bill = await ok<{ id: number }>(
		await page.request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name,
				expectedCents: 12000,
				actualCents: 12000,
				firstOn: on,
				repeat: 'monthly',
				split: {
					groupId: f.groupId,
					billTypeId: f.billTypeId,
					payerId: f.ownerId,
					portions: [
						{ personId: f.ownerId, bp: 7000 },
						{ personId: f.caseyId, bp: 3000 }
					]
				}
			}
		})
	);
	const ended = await page.request.delete(`/api/v1/bills/${bill.id}/split`, { headers: origin });
	expect(ended.ok(), await ended.text()).toBe(true);
	const month = on.slice(0, 7);
	const view = await ok<{ version: number; bills: { entryId: number; name: string }[] }>(
		await f.casey.request.get(`/api/v1/groups/${f.groupId}/months/${month}`)
	);
	return { month, entryId: view.bills.find((b) => b.name === name)!.entryId };
}

test('a member changes and clears what an ended split kept', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'Ended entry');
	const on = addDays(f.today, -1);
	const { month, entryId } = await endedEntry(page, f, on);
	await ok(
		await page.request.post(`/api/v1/groups/${f.groupId}/bill-types`, {
			headers: origin,
			data: {
				name: 'Travel',
				portions: [
					{ personId: f.ownerId, bp: 5000 },
					{ personId: f.caseyId, bp: 5000 }
				]
			}
		})
	);
	const { casey } = f;
	const splits = `/splits?group=${f.groupId}&month=${month}`;
	const popup = casey.getByRole('dialog', { name: 'City Electric' });
	const row = casey.getByRole('row').filter({ hasText: 'City Electric' });
	await casey.goto(`${splits}&entry=${entryId}`);
	await expect(popup.getByLabel('Date')).toHaveValue(on);
	const amount = popup.getByLabel('Amount');
	await expect(amount).toHaveValue('120.00');
	const clear = popup.getByRole('button', { name: 'Clear the amount' });

	// Amount and Date sit side by side, and one below the other on a narrow phone.
	const wide = casey.viewportSize()!;
	const boxes = async (width: number) => {
		await casey.setViewportSize({ width, height: 844 });
		return Promise.all(
			[amount, popup.getByLabel('Date')].map(async (field) => (await field.boundingBox())!)
		) as Promise<[Box, Box]>;
	};
	const [left, right] = await boxes(390);
	expect(left.x + left.width).toBeLessThan(right.x);
	const [above, below] = await boxes(320);
	expect(above.y + above.height).toBeLessThan(below.y);
	await casey.setViewportSize(wide);

	// The buttons end where the form does.
	const box = (await popup.locator('form').boundingBox())!;
	const save = (await popup.getByRole('button', { name: 'Save' }).boundingBox())!;
	expect(Math.abs(box.x + box.width - save.x - save.width)).toBeLessThan(2);

	// Another bill type brings its own percentages. The first one brings back the entry's.
	const percent = popup.getByRole('group', { name: 'Split' }).getByRole('textbox');
	const own = await percent.evaluateAll((els) => els.map((e) => (e as HTMLInputElement).value));
	expect([...own].sort()).toEqual(['30', '70']);
	await popup.getByLabel('Bill type').selectOption({ label: 'Travel' });
	await expect(percent.first()).toHaveValue('50');
	await popup.getByLabel('Bill type').selectOption({ label: 'Household' });
	for (const [i, value] of own.entries()) await expect(percent.nth(i)).toHaveValue(value);

	await clear.click();
	await expect(amount).toBeFocused();
	await expect(amount).toHaveValue('');
	await expect(clear).toHaveCount(0);
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await expect(row).toContainText('Overdue');

	await casey.goto(`${splits}&entry=${entryId}`);
	await expect(amount).toHaveValue('');
	await amount.fill('118.50');
	await popup.getByRole('button', { name: 'Save' }).click();
	await expect(popup).toBeHidden();
	await expect(row).toContainText('$118.50');
});

test('a payment that moves to another month late leaves its old month', async ({
	page,
	browser
}, info) => {
	const f = await family(page, browser, info, 'Late month');
	const { casey } = f;
	await readyToHold(casey.context());
	const on = addDays(f.today, -1);
	const { month, entryId } = await endedEntry(page, f, on);
	const next = await endedEntry(page, f, on, 'County Water');
	const splits = `/splits?group=${f.groupId}&month=${month}`;
	const popup = (name: string) => casey.getByRole('dialog', { name });
	const row = casey.getByRole('row').filter({ hasText: 'City Electric' });
	await casey.goto(`${splits}&entry=${entryId}`);
	await popup('City Electric')
		.getByLabel('Date')
		.fill(addDays(`${month}-01`, -5));
	const held = await hold(casey, 'PATCH', new RegExp(`/entries/${entryId}$`));
	await popup('City Electric').getByRole('button', { name: 'Save' }).click();
	await held.answered;
	await casey.keyboard.press('Escape');
	await expect(casey).toHaveURL(new RegExp(`month=${month}$`));
	await expect(row).toHaveCount(1);
	await follow(casey, `${splits}&entry=${next.entryId}`);
	await popup('County Water').getByLabel('Comment').fill('Meter read');
	await held.release();
	await expect(row).toHaveCount(0);
	await expect(popup('County Water').getByLabel('Comment')).toHaveValue('Meter read');
	await expect(casey).toHaveURL(new RegExp(`entry=${next.entryId}$`));
});

test('a member links a transaction to what an ended split kept', async ({
	page,
	browser
}, info) => {
	const f = await family(page, browser, info, 'Ended link');
	const on = addDays(f.today, -1);
	const { month, entryId } = await endedEntry(page, f, on);
	const said = await f.casey.request.patch(`/api/v1/groups/${f.groupId}/entries/${entryId}`, {
		headers: origin,
		data: { comment: 'Winter rate', clearActual: true }
	});
	expect(said.ok(), await said.text()).toBe(true);
	// The transaction is the owner's here: Casey is the same member everywhere.
	const { today } = f;
	const context = await browser.newContext();
	opened.push(context);
	const p = await context.newPage();
	await signInNew(p, info, 'Ended payer');
	const me = await ok<{ person: { id: number } }>(await p.request.get('/api/v1/me'));
	await ok(
		await page.request.post(`/api/v1/groups/${f.groupId}/members`, {
			headers: origin,
			data: { personId: me.person.id }
		})
	);
	const cash = await manualAccount(p.request, 'Payer cash', 'checking', 50000, addDays(today, -5));
	await entry(p.request, cash.id, today, -11850, 'POWER OFFICE');
	await p.goto(`/accounts/${cash.id}`);
	const list = p.getByRole('region', { name: 'Transactions' });
	await rowAction(list, 'POWER OFFICE', 'Link');
	const below = await openRow(list, 'POWER OFFICE');
	await below
		.getByLabel('Bill', { exact: true })
		.selectOption({ label: `City Electric, ${f.groupName}, ${longDay(on)}, expected $120` });
	await expect(below.getByLabel('Due date')).toHaveCount(0);
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	const unlink = below.getByRole('button', { name: /^Unlink/ });
	await expect(unlink).toBeVisible();
	const view = await ok<{ bills: { actualCents?: number }[] }>(
		await p.request.get(`/api/v1/groups/${f.groupId}/months/${month}`)
	);
	expect(view.bills.map((b) => b.actualCents)).toEqual([11850]);

	// Its comment stays in the group, so Unlink does not ask.
	await unlink.click();
	await expect(unlink).toHaveCount(0);
	await expect(p.locator('dialog[open]')).toHaveCount(0);
	// Nobody has paid it, so it has no amount any more.
	const open = await ok<{ bills: { actualCents?: number }[] }>(
		await p.request.get(`/api/v1/groups/${f.groupId}/months/${month}`)
	);
	expect(open.bills.map((b) => b.actualCents)).toEqual([undefined]);
});

test('a payment in a settled month is read-only in its popup', async ({ page, browser }, info) => {
	const f = await family(page, browser, info, 'Settled entry');
	const cash = await manualAccount(page.request, 'Settled cash', 'checking', 50000, f.today);
	const spent = await entry(page.request, cash.id, f.today, -3000, 'PIZZA PLACE');
	const { entryId } = await ok<{ entryId: number }>(
		await page.request.put(`/api/v1/transactions/${spent.id}/split`, {
			headers: origin,
			data: { groupId: f.groupId, billTypeId: f.billTypeId, payerId: f.ownerId }
		})
	);
	const month = `/api/v1/groups/${f.groupId}/months/${f.today.slice(0, 7)}`;
	const { version } = await ok<{ version: number }>(await page.request.get(month));
	await ok(await page.request.post(`${month}/settle`, { headers: origin, data: { version } }));
	await f.casey.goto(`/splits?group=${f.groupId}&entry=${entryId}`);
	const popup = f.casey.getByRole('dialog', { name: 'PIZZA PLACE', exact: true });
	await expect(popup).toContainText('is settled. Reopen it in History to change this bill.');
	await expect(popup).toContainText('$30');
	await expect(popup.getByRole('textbox')).toHaveCount(0);
	await expect(popup.getByRole('button')).toHaveCount(1);
});
