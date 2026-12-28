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
import { ok, origin, ownGroup } from './seed';

// An answer can come after its popup closed, after another one opened, or after
// the person left. It closes nothing else, and a failure is still said.
test.beforeEach(({ context }) => readyToHold(context));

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

	// Nor does a removal that is done send the person to Overview.
	await page.goto(`/accounts/${s.cash.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account Settings' }).click();
	await page.getByRole('button', { name: 'Remove account' }).click();
	const removed = await hold(page, 'DELETE', new RegExp(`/accounts/${s.cash.id}$`));
	await page
		.getByRole('dialog', { name: 'Remove Household cash?' })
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
	await expect(page.getByRole('heading', { name: 'Shared bills' })).toBeFocused();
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
