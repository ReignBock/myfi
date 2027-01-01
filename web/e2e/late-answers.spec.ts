import type { Locator, Page, TestInfo } from '@playwright/test';
import { expect, test } from './fixtures';
import {
	follow,
	hold,
	longDay,
	openRow,
	readyToHold,
	rowAction,
	signInNew,
	transactionRow
} from './helpers';
import { closeSeeds, ok, origin, ownGroup, seedGroup } from './seed';

// An answer can come after its popup closed, after another one opened, or after
// the person left. It closes nothing else, and a failure is still said.
test.beforeEach(({ context }) => readyToHold(context));
test.afterEach(closeSeeds);

function addDays(d: string, days: number): string {
	const t = new Date(`${d}T00:00:00Z`);
	t.setUTCDate(t.getUTCDate() + days);
	return t.toISOString().slice(0, 10);
}

async function post<T = { id: number }>(page: Page, path: string, data: object): Promise<T> {
	return ok<T>(await page.request.post(`/api/v1${path}`, { headers: origin, data }));
}

/** Someone new in a group of their own, with two unlinked withdrawals on one account. */
async function spender(page: Page, info: TestInfo, base: string) {
	const name = await signInNew(page, info, base);
	const me = await ok<{ person: { id: number }; today: string }>(
		await page.request.get('/api/v1/me')
	);
	const group = await ownGroup(page.request, name);
	const [type] = await ok<{ id: number }[]>(
		await page.request.get(`/api/v1/groups/${group.id}/bill-types`)
	);
	const cash = await post(page, '/accounts', {
		name: 'Late cash',
		kind: 'checking',
		startingBalanceCents: 100000,
		startingOn: addDays(me.today, -20)
	});
	const spend = (description: string, amountCents: number) =>
		post(page, `/accounts/${cash.id}/entries`, { postedOn: me.today, amountCents, description });
	const coffee = await spend('COFFEE SHOP', -1500);
	const books = await spend('BOOK STORE', -2500);
	const split = async (id: number, comment?: string) =>
		ok<{ entryId: number }>(
			await page.request.put(`/api/v1/transactions/${id}/split`, {
				headers: origin,
				data: { groupId: group.id, billTypeId: type!.id, payerId: me.person.id, comment }
			})
		);
	const list = page.getByRole('region', { name: 'Transactions' });
	return { today: me.today, group, cash, coffee, books, split, list, spend };
}

function splitButton(list: Locator, name: string) {
	return transactionRow(list, name).getByRole('button', { name: 'Split this transaction' });
}

const said = (page: Page, text: string) =>
	page.getByRole('main').getByRole('status').getByText(text, { exact: true });

/**
 * Closes a popup from the keyboard. Chrome lets the second Escape close a dialog that
 * keeps itself open, and another one closes the tip of the button that has the focus again.
 */
async function escape(page: Page, popup: Locator) {
	await expect(async () => {
		await page.keyboard.press('Escape');
		await expect(popup).toBeHidden({ timeout: 100 });
		await expect(page.getByRole('tooltip')).toBeHidden({ timeout: 100 });
	}).toPass();
}

test('a late save closes no popup opened after its own', async ({ page }, info) => {
	const s = await spender(page, info, 'Late popups');
	await page.goto(`/accounts/${s.cash.id}`);
	const splitting = page.getByRole('dialog', { name: 'Split this transaction' });

	// A split of one transaction ends while another is being split.
	await splitButton(s.list, 'COFFEE SHOP').click();
	const split = await hold(page, 'PUT', new RegExp(`/transactions/${s.coffee.id}/split$`));
	await expect(splitting.getByLabel('Bill type')).toBeVisible();
	await splitting.getByRole('button', { name: 'Save' }).click();
	await split.answered;
	await escape(page, splitting);
	await splitButton(s.list, 'BOOK STORE').click();
	await splitting.getByLabel('Name').fill('Birthday books');
	await split.release();
	await expect(transactionRow(s.list, 'COFFEE SHOP')).toContainText('Split');
	await expect(splitting.getByLabel('Name')).toHaveValue('Birthday books');
	await escape(page, splitting);

	// A bill made of one transaction ends while its split form is open.
	await rowAction(s.list, 'BOOK STORE', 'Make a bill');
	const making = page.getByRole('dialog', { name: 'Make a bill' });
	const made = await hold(page, 'POST', new RegExp(`/transactions/${s.books.id}/bill$`));
	await making.getByRole('button', { name: 'Save' }).click();
	await made.answered;
	await escape(page, making);
	await rowAction(s.list, 'COFFEE SHOP', 'Edit split');
	const editing = page.getByRole('dialog', { name: 'COFFEE SHOP' });
	await editing.getByLabel('Comment').fill('With cake');
	await made.release();
	await expect(transactionRow(s.list, 'BOOK STORE')).toContainText('Bill');
	await expect(editing.getByLabel('Comment')).toHaveValue('With cake');
});

test('a late save leaves a form typed in another row alone', async ({ page }, info) => {
	const s = await spender(page, info, 'Late rows');
	await page.goto(`/accounts/${s.cash.id}`);
	const splitting = page.getByRole('dialog', { name: 'Split this transaction' });
	await splitButton(s.list, 'COFFEE SHOP').click();
	const split = await hold(page, 'PUT', new RegExp(`/transactions/${s.coffee.id}/split$`));
	await expect(splitting.getByLabel('Bill type')).toBeVisible();
	await splitting.getByRole('button', { name: 'Save' }).click();
	await split.answered;
	await escape(page, splitting);
	await rowAction(s.list, 'BOOK STORE', 'Edit');
	const below = await openRow(s.list, 'BOOK STORE');
	await below.getByLabel('Description').fill('Birthday books');
	await split.release();
	await expect(transactionRow(s.list, 'COFFEE SHOP')).toContainText('Split');
	await expect(below.getByLabel('Description')).toHaveValue('Birthday books');
});

test('a save that fails after its popup closed is said on the page', async ({ page }, info) => {
	const s = await spender(page, info, 'Lost popups');
	const pens = await s.spend('PEN SHOP', -900);
	await s.split(pens.id);
	await page.goto(`/accounts/${s.cash.id}`);
	const fails = async (popup: Locator, method: string, path: RegExp, save = 'Save') => {
		const held = await hold(page, method, path, true);
		await popup.getByRole('button', { name: save, exact: true }).click();
		await held.answered;
		await escape(page, popup);
		await held.release();
	};

	await splitButton(s.list, 'COFFEE SHOP').click();
	const splitting = page.getByRole('dialog', { name: 'Split this transaction' });
	await expect(splitting.getByLabel('Bill type')).toBeVisible();
	await fails(splitting, 'PUT', new RegExp(`/transactions/${s.coffee.id}/split$`));
	const lines = [said(page, 'COFFEE SHOP: The split could not be saved. Try again.')];
	await expect(lines[0]!).toBeVisible();

	await rowAction(s.list, 'BOOK STORE', 'Make a bill');
	const making = page.getByRole('dialog', { name: 'Make a bill' });
	await fails(making, 'POST', new RegExp(`/transactions/${s.books.id}/bill$`));
	lines.push(said(page, 'BOOK STORE: The bill could not be saved. Try again.'));

	await rowAction(s.list, 'PEN SHOP', 'Edit split');
	const editing = page.getByRole('dialog', { name: 'PEN SHOP' });
	await editing.getByLabel('Comment').fill('Blue ones');
	await fails(editing, 'PATCH', /\/entries\/\d+$/);
	lines.push(said(page, 'PEN SHOP: The bill could not be saved. Try again.'));

	await rowAction(s.list, 'BOOK STORE', 'Delete');
	const removing = page.getByRole('dialog', { name: 'Delete this transaction?' });
	await fails(removing, 'DELETE', new RegExp(`/entries/${s.books.id}$`), 'Delete');
	lines.push(said(page, 'BOOK STORE: The transaction could not be removed. Try again.'));

	// The account's own popups say it with the account's name.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings' }).click();
	const settings = page.getByRole('dialog', { name: 'Account Settings' });
	await settings.getByLabel('Name in myFi').fill('Household cash');
	await fails(settings, 'PATCH', new RegExp(`/accounts/${s.cash.id}$`), 'Save name');
	lines.push(said(page, 'Late cash: The account could not be changed. Try again.'));

	await page.getByRole('button', { name: 'Add a transaction' }).click();
	const adding = page.getByRole('dialog', { name: 'Add a transaction' });
	await adding.getByLabel('Description').fill('Bus ticket');
	await adding.getByLabel('Amount').fill('3');
	await fails(adding, 'POST', new RegExp(`/accounts/${s.cash.id}/entries$`), 'Add transaction');
	lines.push(said(page, 'Bus ticket: The transaction could not be added. Try again.'));

	for (const line of lines) await expect(line).toBeVisible();
	// They stay in view further down, and go when the person closes them.
	await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
	await expect(lines[0]!).toBeInViewport();
	await page.getByRole('main').getByRole('button', { name: 'Close', exact: true }).click();
	for (const line of lines) await expect(line).toHaveCount(0);
});

test('a row action that fails after the person left is said where they are', async ({
	page
}, info) => {
	const s = await spender(page, info, 'Lost rows');
	await s.split(s.coffee.id);
	await page.goto(`/accounts/${s.cash.id}`);
	const below = await openRow(s.list, 'COFFEE SHOP');
	const held = await hold(page, 'DELETE', new RegExp(`/transactions/${s.coffee.id}/links$`), true);
	await below.getByRole('button', { name: /^Unlink/ }).click();
	await held.answered;
	await follow(page, '/income');
	await expect(page.getByRole('heading', { name: 'Income', level: 1 })).toBeVisible();
	await held.release();
	const line = said(page, 'COFFEE SHOP: The link could not be removed. Try again.');
	await expect(line).toBeVisible();
	// Said once.
	await follow(page, `/accounts/${s.cash.id}`);
	await expect(page.getByRole('heading', { name: 'Late cash', level: 1 })).toBeVisible();
	await expect(line).toHaveCount(0);
});

/** The button that opens and closes a transaction's row. */
const details = (list: Locator, name: string) =>
	list.getByRole('button', { name: new RegExp(`^Details for ${name}`) });

test('a row action that fails after its row closed is said on the page', async ({ page }, info) => {
	const s = await spender(page, info, 'Closed rows');
	await s.split(s.coffee.id);
	await post(page, `/accounts/${s.cash.id}/expected`, {
		postedOn: s.today,
		amountCents: 700,
		description: 'BOTTLE RETURN',
		repeat: 'none'
	});
	await page.goto(`/accounts/${s.cash.id}`);
	const fails = async (name: string, action: string | RegExp, method: string, path: RegExp) => {
		const below = await openRow(s.list, name);
		const held = await hold(page, method, path, true);
		await below.getByRole('button', { name: action, exact: true }).click();
		await held.answered;
		await details(s.list, name).click();
		await expect(details(s.list, name)).toHaveAttribute('aria-expanded', 'false');
		await held.release();
		await page.context().unroute(path);
	};
	const coffee = `/transactions/${s.coffee.id}`;
	await fails('COFFEE SHOP', /^Unlink/, 'DELETE', new RegExp(`${coffee}/links$`));
	const lines = [said(page, 'COFFEE SHOP: The link could not be removed. Try again.')];
	await expect(lines[0]!).toBeVisible();
	await fails('COFFEE SHOP', 'Edit split', 'GET', /\/groups\/\d+\/entries\/\d+$/);
	lines.push(said(page, 'COFFEE SHOP: The split could not be loaded. Try again.'));
	await fails('BOOK STORE', 'Make a bill', 'GET', /\/api\/v1\/accounts$/);
	lines.push(said(page, 'BOOK STORE: The form could not be loaded. Try again.'));
	await fails('BOTTLE RETURN', 'Paid another way', 'POST', /\/transactions\/\d+\/handled$/);
	lines.push(said(page, 'BOTTLE RETURN: It could not be saved. Try again.'));
	for (const line of lines) await expect(line).toBeVisible();
	// A row that opens again says nothing twice, and an open one says it itself.
	const below = await openRow(s.list, 'COFFEE SHOP');
	await expect(below.getByRole('alert')).toHaveCount(0);
	const held = await hold(page, 'DELETE', new RegExp(`${coffee}/links$`), true);
	await below.getByRole('button', { name: /^Unlink/ }).click();
	await held.answered;
	await held.release();
	await expect(below.getByRole('alert')).toHaveText('The link could not be removed. Try again.');
});

test('a row action that fails after another month is picked is said on the page', async ({
	page
}, info) => {
	const s = await spender(page, info, 'Other month');
	await s.split(s.coffee.id);
	await page.goto(`/accounts/${s.cash.id}`);
	await page.getByRole('button', { name: 'Show by Count' }).click();
	await page
		.getByRole('list', { name: 'Show by' })
		.getByRole('button', { name: 'Month', exact: true })
		.click();
	const below = await openRow(s.list, 'COFFEE SHOP');
	const held = await hold(page, 'DELETE', new RegExp(`/transactions/${s.coffee.id}/links$`), true);
	await below.getByRole('button', { name: /^Unlink/ }).click();
	await held.answered;
	await s.list.getByRole('button', { name: 'Earlier month' }).click();
	await expect(transactionRow(s.list, 'COFFEE SHOP')).toHaveCount(0);
	await held.release();
	await expect(said(page, 'COFFEE SHOP: The link could not be removed. Try again.')).toBeVisible();
});

test('a link that is saved after its row closed closes its form', async ({ page }, info) => {
	const s = await spender(page, info, 'Closed link');
	await post(page, '/bills', {
		name: 'Coffee club',
		expectedCents: 1500,
		firstOn: s.today,
		repeat: 'monthly',
		paidFromAccountId: s.cash.id
	});
	await page.goto(`/accounts/${s.cash.id}`);
	await rowAction(s.list, 'COFFEE SHOP', 'Link');
	const below = await openRow(s.list, 'COFFEE SHOP');
	await expect(below.getByLabel('Due date')).toBeVisible();
	const held = await hold(page, 'POST', new RegExp(`/transactions/${s.coffee.id}/links$`));
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	await held.answered;
	await details(s.list, 'COFFEE SHOP').click();
	await held.release();
	// The row goes by its bill's name now.
	const linked = await openRow(s.list, 'Coffee club');
	await expect(linked.getByRole('button', { name: /^Undo link|^Unlink/ })).toBeVisible();
	await expect(linked.getByRole('group', { name: 'Link to' })).toHaveCount(0);
});

test('a payment that was being read opens over no menu of Splits', async ({ page }, info) => {
	const s = await spender(page, info, 'Split read menu');
	const a = await s.split(s.coffee.id);
	const splits = `/splits?group=${s.group.id}&month=${s.today.slice(0, 7)}`;
	await page.goto(splits);
	await expect(page.getByRole('link', { name: 'COFFEE SHOP' })).toBeVisible();
	const read = await hold(page, 'GET', new RegExp(`/entries/${a.entryId}$`));
	await follow(page, `${splits}&entry=${a.entryId}`);
	await read.answered;
	await page.getByRole('button', { name: 'Group menu' }).click();
	await expect(page.getByRole('dialog', { name: 'Group menu' })).toBeVisible();
	await read.release();
	await expect(page).not.toHaveURL(/entry=/);
	await expect(page.locator('dialog[open]')).toHaveCount(1);
	await expect(page.getByRole('dialog', { name: 'Group menu' })).toBeVisible();
});

test('a form that was being read opens over no other popup', async ({ page }, info) => {
	const s = await spender(page, info, 'Late reads');
	await s.split(s.coffee.id);
	await page.goto(`/accounts/${s.cash.id}`);
	const read = await hold(page, 'GET', /\/groups\/\d+\/entries\/\d+$/);
	await rowAction(s.list, 'COFFEE SHOP', 'Edit split');
	await read.answered;
	await splitButton(s.list, 'BOOK STORE').click();
	const splitting = page.getByRole('dialog', { name: 'Split this transaction' });
	await splitting.getByLabel('Name').fill('Birthday books');
	await read.release();
	await page.waitForTimeout(300);
	await expect(page.locator('dialog[open]')).toHaveCount(1);
	await expect(splitting.getByLabel('Name')).toHaveValue('Birthday books');
});

test('a late save of an account leaves the next account alone', async ({ page }, info) => {
	const s = await spender(page, info, 'Late account');
	const other = await post(page, '/accounts', {
		name: 'Other cash',
		kind: 'checking',
		startingBalanceCents: 5000,
		startingOn: s.today
	});
	const heading = page.getByRole('heading', { name: 'Other cash', level: 1 });
	await page.goto(`/accounts/${s.cash.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings' }).click();
	await page.getByLabel('Name in myFi').fill('Household cash');
	const renamed = await hold(page, 'PATCH', new RegExp(`/accounts/${s.cash.id}$`));
	await page.getByRole('button', { name: 'Save name' }).click();
	await renamed.answered;
	await follow(page, `/accounts/${other.id}`);
	await expect(heading).toBeVisible();
	await renamed.release();
	await page.waitForTimeout(300);
	await expect(heading).toBeVisible();

	// The next account's settings do not say that their own form is saved.
	const settings = page.getByRole('dialog', { name: 'Account Settings' });
	const openSettings = async () => {
		await page.getByRole('button', { name: 'Account menu' }).click();
		await page.getByRole('button', { name: 'Account Settings' }).click();
		await expect(settings.getByLabel('Name in myFi')).toBeVisible();
	};
	for (const [label, value, save] of [
		['Name in myFi', 'Kitchen cash', 'Save name'],
		['Login page', 'https://bank.example', 'Save login page']
	] as const) {
		await page.goto(`/accounts/${s.cash.id}`);
		await openSettings();
		await settings.getByLabel(label).fill(value);
		const path = new RegExp(`/accounts/${s.cash.id}$`);
		const saved = await hold(page, 'PATCH', path);
		await settings.getByRole('button', { name: save }).click();
		await saved.answered;
		await follow(page, `/accounts/${other.id}`);
		await expect(heading).toBeVisible();
		await openSettings();
		await saved.release();
		await page.waitForTimeout(300);
		await expect(settings.getByText(/saved\.$/)).toHaveCount(0);
		await page.context().unroute(path);
	}

	// Nor does a removal that is done send the person to Overview.
	await page.goto(`/accounts/${s.cash.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings' }).click();
	await page.getByRole('button', { name: 'Remove account' }).click();
	const removed = await hold(page, 'DELETE', new RegExp(`/accounts/${s.cash.id}$`));
	await page
		.getByRole('dialog', { name: 'Remove Kitchen cash?' })
		.getByRole('button', { name: 'Remove', exact: true })
		.click();
	await removed.answered;
	await follow(page, `/accounts/${other.id}`);
	await expect(heading).toBeVisible();
	await removed.release();
	await page.waitForTimeout(300);
	await expect(page).toHaveURL(new RegExp(`/accounts/${other.id}$`));
});

test('a deposit linked late closes no other popup of the finance day', async ({ page }, info) => {
	const s = await spender(page, info, 'Late deposit');
	const set = await page.request.put('/api/v1/me/finance-days', {
		headers: origin,
		data: { days: [Number(addDays(s.today, -5).slice(8))] }
	});
	expect(set.ok()).toBe(true);
	const on = addDays(s.today, -2);
	await post(page, `/accounts/${s.cash.id}/pay-sources`, {
		name: 'Salary',
		amountCents: 250000,
		schedule: 'weekly',
		startOn: on,
		stoppedOn: addDays(on, 1),
		closedDay: 'keep'
	});
	await s.spend('Paycheck', 240000);
	await page.goto('/finance-day');
	const choose = async (fails: boolean) => {
		await page.getByRole('button', { name: 'Choose the deposit' }).click();
		const popup = page.getByRole('dialog', { name: 'Choose the deposit' });
		const held = await hold(page, 'POST', /\/pay-sources\/\d+\/answers$/, fails);
		await popup.getByRole('button', { name: /^Link Paycheck/ }).click();
		await held.answered;
		await page.keyboard.press('Escape');
		await expect(popup).toBeHidden();
		await page.getByRole('button', { name: 'Out', exact: true }).click();
		await expect(page.getByRole('dialog', { name: 'Out' })).toBeVisible();
		await held.release();
		await page.waitForTimeout(300);
		await expect(page.getByRole('dialog', { name: 'Out' })).toBeVisible();
		await page.keyboard.press('Escape');
	};
	await choose(true);
	await expect(said(page, 'Salary: The deposit could not be linked. Try again.')).toBeVisible();
	await page.unrouteAll();
	await page.context().unrouteAll();
	await readyToHold(page.context());
	await page.reload();
	await choose(false);
	await expect(page.getByText('has not arrived')).toHaveCount(0);
});

test('Back, Forward and another payment keep the popup of Splits right', async ({ page }, info) => {
	const s = await spender(page, info, 'Split history');
	const month = s.today.slice(0, 7);
	const [a, b] = [await s.split(s.coffee.id), await s.split(s.books.id)];
	const splits = `/splits?group=${s.group.id}&month=${month}`;
	const popup = (name: string) => page.getByRole('dialog', { name });
	await page.goto(splits);
	await expect(page.getByRole('link', { name: 'COFFEE SHOP' })).toBeVisible();
	await follow(page, `${splits}&entry=${a.entryId}`);
	await expect(popup('COFFEE SHOP')).toBeVisible();
	await page.goBack();
	await expect(popup('COFFEE SHOP')).toBeHidden();
	await expect(page).toHaveURL(new RegExp(`month=${month}$`));
	await page.goForward();
	await expect(popup('COFFEE SHOP')).toBeVisible();
	await follow(page, `${splits}&entry=${b.entryId}`);
	await expect(popup('BOOK STORE')).toBeVisible();
	await expect(popup('COFFEE SHOP')).toBeHidden();
	await expect(page).toHaveURL(new RegExp(`entry=${b.entryId}$`));

	// A save that ends late leaves the payment that is open now.
	await popup('BOOK STORE').getByLabel('Comment').fill('Late');
	const held = await hold(page, 'PATCH', new RegExp(`/entries/${b.entryId}$`));
	await popup('BOOK STORE').getByRole('button', { name: 'Save' }).click();
	await held.answered;
	await page.keyboard.press('Escape');
	await expect(page).toHaveURL(new RegExp(`month=${month}$`));
	await follow(page, `${splits}&entry=${a.entryId}`);
	await popup('COFFEE SHOP').getByLabel('Comment').fill('With cake');
	await held.release();
	await expect(page.getByText('Late', { exact: true })).toBeVisible();
	await expect(popup('COFFEE SHOP').getByLabel('Comment')).toHaveValue('With cake');
	await expect(page).toHaveURL(new RegExp(`entry=${a.entryId}$`));

	// The next popup that closes stays in its own month.
	await page.keyboard.press('Escape');
	await expect(page).toHaveURL(new RegExp(`month=${month}$`));
});

test('a payment that cannot be read offers to try again', async ({ page }, info) => {
	const s = await spender(page, info, 'Split read');
	const a = await s.split(s.coffee.id);
	const path = new RegExp(`/entries/${a.entryId}$`);
	await page.context().route(path, (route) => route.fulfill({ status: 500 }));
	await page.goto(`/splits?group=${s.group.id}&entry=${a.entryId}`);
	await expect(page.getByText('This month could not be loaded.')).toBeVisible();
	await expect(page.getByText('That bill is no longer split.')).toHaveCount(0);
	await page.context().unroute(path);
	await page.getByRole('button', { name: 'Try again' }).click();
	await expect(page.getByRole('dialog', { name: 'COFFEE SHOP' })).toBeVisible();
});

test('the focus goes on after a payment is removed from Splits', async ({ page }, info) => {
	const s = await spender(page, info, 'Split removal');
	const month = s.today.slice(0, 7);
	const entries = [await s.split(s.coffee.id), await s.split(s.books.id)];
	const remove = async () => {
		const popup = page.locator('dialog[open]');
		await popup.getByRole('button', { name: 'Remove' }).click();
		await page
			.getByRole('dialog', { name: /^Remove this from/ })
			.getByRole('button', { name: 'Remove' })
			.click();
		await expect(page.locator('dialog[open]')).toHaveCount(0);
	};
	const splits = `/splits?group=${s.group.id}&month=${month}`;
	await page.goto(`${splits}&entry=${entries[0]!.entryId}`);
	await remove();
	await expect(page.getByRole('link', { name: 'BOOK STORE' })).toBeFocused();
	await follow(page, `${splits}&entry=${entries[1]!.entryId}`);
	await remove();
	await expect(page.getByRole('heading', { name: 'Split bills' })).toBeFocused();
});

test('the link picker goes on after a failed read', async ({ page }, info) => {
	const s = await spender(page, info, 'Picker read');
	const bill = (name: string) =>
		post(page, '/bills', {
			name,
			expectedCents: 1500,
			firstOn: s.today,
			repeat: 'monthly',
			paidFromAccountId: s.cash.id
		});
	const [power] = [await bill('Power'), await bill('Water')];
	const path = new RegExp(`/bills/${power.id}$`);
	await page.context().route(path, (route) => route.fulfill({ status: 500 }));
	await page.goto(`/accounts/${s.cash.id}`);
	await rowAction(s.list, 'COFFEE SHOP', 'Link');
	const below = await openRow(s.list, 'COFFEE SHOP');
	await below.getByLabel('Bill', { exact: true }).selectOption({ label: 'Power' });
	const failed = below.getByRole('alert');
	await expect(failed).toContainText('The due dates could not be loaded.');
	await expect(below.getByRole('button', { name: 'Cancel' })).toBeVisible();
	await below.getByLabel('Bill', { exact: true }).selectOption({ label: 'Water' });
	await expect(below.getByLabel('Due date')).toBeVisible();
	await below.getByLabel('Bill', { exact: true }).selectOption({ label: 'Power' });
	await expect(failed).toBeVisible();
	await page.context().unroute(path);
	await below.getByRole('button', { name: 'Try again' }).click();
	await expect(below.getByLabel('Due date')).toContainText(longDay(s.today));
});

test('a dialog that fails after it closed names what it is about', async ({ page }, info) => {
	const s = await spender(page, info, 'Named dialogs');
	const { name: group } = await ok<{ name: string }>(
		await page.request.get(`/api/v1/groups/${s.group.id}`)
	);
	const { person } = await ok<{ person: { name: string } }>(await page.request.get('/api/v1/me'));
	await s.split(s.coffee.id);
	await post(page, `/accounts/${s.cash.id}/pay-sources`, {
		name: 'Salary',
		amountCents: 250000,
		schedule: 'weekly',
		startOn: s.today,
		closedDay: 'keep'
	});
	const fails = async (
		open: string | RegExp | (() => Promise<void>),
		confirm: string,
		method: string,
		path: RegExp
	) => {
		if (typeof open === 'function') await open();
		else await page.getByRole('main').getByRole('button', { name: open }).click();
		const dialog = page.locator('dialog[open]');
		const held = await hold(page, method, path, true);
		await dialog.getByRole('button', { name: confirm, exact: true }).click();
		await held.answered;
		await escape(page, dialog);
		await held.release();
		await page.context().unroute(path);
	};
	const [year, m] = s.today.split('-').map(Number) as [number, number];
	const month = new Intl.DateTimeFormat('en-US', { month: 'long', timeZone: 'UTC' }).format(
		new Date(Date.UTC(year, m - 1, 1))
	);

	const splits = `/splits?group=${s.group.id}&month=${s.today.slice(0, 7)}`;
	await page.goto(splits);
	await fails(`Mark ${month} settled`, 'Settle', 'POST', /\/settle$/);
	await expect(said(page, `${group}: ${month} could not be settled. Try again.`)).toBeVisible();

	const { version } = await ok<{ version: string }>(
		await page.request.get(`/api/v1/groups/${s.group.id}/months/${s.today.slice(0, 7)}`)
	);
	await post(page, `/groups/${s.group.id}/months/${s.today.slice(0, 7)}/settle`, { version });
	await page.goto(`/history?group=${s.group.id}`);
	await fails(/^Reopen/, 'Reopen', 'POST', /\/reopen$/);
	await expect(
		said(page, `${group}: ${month} ${year} could not be reopened. Try again.`)
	).toBeVisible();

	await page.goto(`/groups/${s.group.id}/settings`);
	await fails('Archive Household', 'Archive', 'POST', /\/archive$/);
	await expect(
		said(page, 'Household: The bill type could not be archived. Try again.')
	).toBeVisible();
	await fails(`Remove ${person.name}`, 'Remove', 'DELETE', /\/members\/\d+$/);
	await expect(
		said(page, `${person.name}: The member could not be removed. Try again.`)
	).toBeVisible();

	await page.goto('/income');
	await fails(
		() => rowAction(page.getByRole('main'), 'Salary', 'Remove'),
		'Remove',
		'DELETE',
		/\/pay-sources\/\d+$/
	);
	await expect(said(page, 'Salary: The income could not be removed. Try again.')).toBeVisible();
});

test('a late name of a group leaves the settings of the next group alone', async ({
	page
}, info) => {
	const s = await spender(page, info, 'Late group');
	const other = await post(page, '/groups', { name: 'Other house' });
	await page.goto(`/groups/${s.group.id}/settings`);
	await page.getByLabel('Group name').fill('Late house');
	const held = await hold(page, 'PATCH', new RegExp(`/groups/${s.group.id}$`));
	await page.getByRole('button', { name: 'Save name' }).click();
	await held.answered;
	await follow(page, `/groups/${other.id}/settings`);
	const heading = page.getByRole('heading', { name: 'Other house', level: 1 });
	await expect(heading).toBeVisible();
	await held.release();
	await page.waitForTimeout(300);
	await expect(heading).toBeVisible();
	await expect(page.getByLabel('Group name')).toHaveValue('Other house');
	await expect(page.getByText('Name saved.')).toHaveCount(0);
});

test('the page has the place for what fails before it is said', async ({ page }, info) => {
	const s = await spender(page, info, 'Said aloud');
	await page.goto(`/accounts/${s.cash.id}`);
	const place = page.getByRole('main').locator('.surface > div > [role=status]');
	const below = await openRow(s.list, 'COFFEE SHOP');
	await expect(place).toHaveCount(1);
	await expect(place).toHaveText('');
	const status = await place.elementHandle();
	const read = await hold(page, 'GET', /\/api\/v1\/accounts$/, true);
	await below.getByRole('button', { name: 'Make a bill' }).click();
	await read.answered;
	await details(s.list, 'COFFEE SHOP').click();
	await read.release();
	const text = 'COFFEE SHOP: The form could not be loaded. Try again.';
	await expect(said(page, text)).toBeVisible();
	expect(await status!.innerText()).toBe(text);
	await page.getByRole('main').getByRole('button', { name: 'Close', exact: true }).click();
	await expect(place).toHaveText('');
	expect(await status!.evaluate((el) => el.isConnected)).toBe(true);
});

test('two reads of one payment open one popup', async ({ page }, info) => {
	const s = await spender(page, info, 'Split read twice');
	const a = await s.split(s.coffee.id);
	const splits = `/splits?group=${s.group.id}&month=${s.today.slice(0, 7)}`;
	await page.goto(splits);
	const row = page.getByRole('link', { name: 'COFFEE SHOP' });
	await expect(row).toBeVisible();
	const path = new RegExp(`/entries/${a.entryId}$`);
	const read = await hold(page, 'GET', path);
	let answers = 0;
	page.on('response', (r) => (answers += path.test(r.url()) ? 1 : 0));
	await follow(page, `${splits}&entry=${a.entryId}`);
	await read.answered;
	await page.goBack();
	await expect(page).not.toHaveURL(/entry=/);
	await page.goForward();
	await expect(page).toHaveURL(/entry=/);
	await read.release();
	await expect.poll(() => answers).toBe(2);
	await page.waitForTimeout(300);
	await expect(page.getByRole('dialog', { name: 'COFFEE SHOP' })).toBeVisible();
	await expect(page).toHaveURL(/entry=/);
});

test('leaving a group late takes nobody away from another screen', async ({
	page,
	browser
}, info) => {
	const s = await seedGroup(page, browser, info, 'Late leaving');
	const path = `/api/v1/groups/${s.groupId}`;
	// Only a member without a percentage can leave.
	const archived = await page.request.post(`${path}/bill-types/${s.billTypeId}/archive`, {
		headers: origin
	});
	expect(archived.ok(), await archived.text()).toBe(true);
	await page.goto(`/groups/${s.groupId}/settings`);
	const own = page.getByRole('listitem').filter({ hasText: '(you)' });
	await own.getByRole('button', { name: /^Remove/ }).click();
	const dialog = page.locator('dialog[open]');
	const held = await hold(page, 'DELETE', new RegExp(`${path}/members/${s.jordanId}$`));
	await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
	await held.answered;
	await escape(page, dialog);
	await follow(page, '/income');
	const heading = page.getByRole('heading', { name: 'Income', level: 1 });
	await expect(heading).toBeVisible();
	await held.release();
	await page.waitForTimeout(500);
	await expect(page).toHaveURL(/\/income$/);
	await expect(heading).toBeVisible();
});

test('a late answer about a member stays with its own group', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Late members');
	const made = await Promise.all(
		['one', 'two'].map((n) =>
			post(page, '/groups', { name: `Late members ${n} ${info.project.name}` })
		)
	);
	const [one, two] = [made[0]!.id, made[1]!.id];
	const add = async (id: number, fails: boolean) => {
		await page.goto(`/groups/${id}/settings`);
		await page.getByLabel('Person to add').selectOption(String(s.caseyId));
		const path = new RegExp(`/groups/${id}/members$`);
		const held = await hold(page, 'POST', path, fails);
		await page.getByRole('button', { name: 'Add member' }).click();
		await held.answered;
		await follow(page, `/groups/${two}/settings`);
		await expect(
			page.getByRole('heading', { name: `Late members two ${info.project.name}`, level: 1 })
		).toBeVisible();
		await held.release();
		await page.context().unroute(path);
	};
	await add(one, false);
	await page.waitForTimeout(300);
	await expect(
		page.getByRole('heading', { name: `Late members two ${info.project.name}`, level: 1 })
	).toBeVisible();
	await expect(page.getByRole('button', { name: /^Remove/ })).toHaveCount(1);

	// One that failed is said there, with the person's name.
	const third = await post(page, '/groups', { name: `Late members three ${info.project.name}` });
	await add(third.id, true);
	await expect(said(page, 'Casey: The member could not be added. Try again.')).toBeVisible();
});

test('a late new account or group takes nobody away from another screen', async ({
	page
}, info) => {
	await signInNew(page, info, 'Late new');
	const heading = page.getByRole('heading', { name: 'Income', level: 1 });
	const forms = [
		{
			path: '/accounts/new',
			label: 'Name',
			save: 'Add account',
			api: /\/api\/v1\/accounts$/,
			failed: 'Late one: The account could not be added. Try again.'
		},
		{
			path: '/groups/new',
			label: 'Group name',
			save: 'Create',
			api: /\/api\/v1\/groups$/,
			failed: 'Late one: The group could not be created. Try again.'
		}
	];
	for (const f of forms)
		for (const fails of [false, true]) {
			await page.goto(f.path);
			await page.getByLabel(f.label, { exact: true }).fill('Late one');
			if (f.path === '/accounts/new') await page.getByLabel(/^Starting balance/).fill('10');
			const held = await hold(page, 'POST', f.api, fails);
			await page.getByRole('main').getByRole('button', { name: f.save }).click();
			await held.answered;
			await follow(page, '/income');
			await expect(heading).toBeVisible();
			await held.release();
			await page.context().unroute(f.api);
			await page.waitForTimeout(300);
			await expect(page).toHaveURL(/\/income$/);
			await expect(said(page, f.failed)).toHaveCount(fails ? 1 : 0);
		}
});

test('an older answer of Income replaces no newer one', async ({ page }, info) => {
	const s = await spender(page, info, 'Late income');
	for (const name of ['Salary', 'Bonus']) {
		await post(page, `/accounts/${s.cash.id}/pay-sources`, {
			name,
			amountCents: 250000,
			schedule: 'weekly',
			startOn: addDays(s.today, 3),
			closedDay: 'keep'
		});
	}
	await page.goto('/income');
	const main = page.locator('main');
	const bonus = main.getByRole('row').filter({ hasText: 'Bonus' });
	await expect(bonus).toBeVisible();
	const edit = page.getByRole('dialog', { name: 'Edit income' });
	const change = async (name: string, amount: string) => {
		await rowAction(main, name, 'Edit');
		await edit.getByLabel('Each payment').fill(amount);
		await edit.getByRole('button', { name: 'Save income' }).click();
		await expect(edit).toBeHidden();
	};

	// The page reads Income after each change. The first read ends last.
	const path = /\/api\/v1\/income$/;
	const first = await hold(page, 'GET', path);
	await change('Salary', '2600');
	await first.answered;
	await page.context().route(path, (route) => route.continue());
	await change('Bonus', '900');
	await expect(bonus).toContainText('$900');
	await first.release();
	await page.waitForTimeout(300);
	await expect(bonus).toContainText('$900');
	await expect(main.getByRole('row').filter({ hasText: 'Salary' })).toContainText('$2,600');
});
