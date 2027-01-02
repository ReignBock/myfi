import type { Page, TestInfo } from '@playwright/test';
import { expect, test } from './fixtures';
import { longDay, signInNew } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as a family member of its own, named for the test and the
// project, so its savings, promotions and finance days never meet another
// project's. page.route does not see requests the service worker answers, so the
// worker is kept out.
test.use({ serviceWorkers: 'block' });

function addDays(d: string, n: number): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1, day + n)).toISOString().slice(0, 10);
}

const dayOf = (d: string) => Number(d.slice(8, 10));

/** Signs in and gives what the tests make their accounts with. */
async function family(page: Page, info: TestInfo, name: string) {
	await signInNew(page, info, name);
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const put = async (path: string, data: object) => {
		const res = await page.request.put(`/api/v1${path}`, { headers: origin, data });
		expect(res.ok(), `${path} answered ${res.status()}: ${await res.text()}`).toBe(true);
	};
	const account = async (name: string, kind: string, startingBalanceCents: number) =>
		(
			await ok<{ id: number }>(
				await page.request.post('/api/v1/accounts', {
					headers: origin,
					data: { name, kind, startingBalanceCents, startingOn: today }
				})
			)
		).id;
	return {
		today,
		account,
		put,
		/** Today is a finance day, and so is the same day of each month. */
		financeDays: () => put('/me/finance-days', { days: [dayOf(today)] }),
		deposit: (to: number, from: number, amountCents: number) =>
			put(`/accounts/${to}/savings-deposit`, { amountCents, fromAccountId: from }),
		entry: async (id: number, amountCents: number, description: string) =>
			ok(
				await page.request.post(`/api/v1/accounts/${id}/entries`, {
					headers: origin,
					data: { postedOn: today, amountCents, description }
				})
			),
		/** A 0% promotion account that pays $10.00 a month until it is paid off. */
		async promotion(name: string, owedCents: number, payoffIn = 170) {
			const id = await account(name, 'promotion', -owedCents);
			await put(`/accounts/${id}/details`, {
				dueDay: dayOf(addDays(today, 10)),
				rateBp: 0,
				paymentCents: 1000,
				promoEndOn: addDays(today, payoffIn + 30),
				postPromoRateBp: 2499,
				purchaseOn: addDays(today, -100),
				purchaseCents: owedCents,
				payoffDays: 30
			});
			return id;
		}
	};
}

const figure = (page: Page, label: string) => page.locator('.figure').filter({ hasText: label });

test('a savings deposit covers a promotion that was short', async ({ page }, info) => {
	const f = await family(page, info, 'Deposit covers');
	await f.financeDays();
	await f.account('Everyday', 'checking', 300000);
	const savings = await f.account('Rainy day', 'savings', 10000);
	const desk = await f.promotion('Desk', 50000);

	// The one savings account pays it off without a choice, and is short.
	await page.goto(`/accounts/${desk}`);
	const cover = figure(page, 'Savings cover');
	await expect(cover.getByText(/^Short \$[\d,]+\.\d{2}$/)).toBeVisible();
	await expect(cover.getByText('from Rainy day', { exact: true })).toBeVisible();
	await expect(cover.getByRole('button', { name: 'About Savings cover' })).toBeVisible();

	await page.goto(`/accounts/${savings}`);
	const pays = page.getByRole('region', { name: 'Pays off' });
	const row = pays.getByRole('row').filter({ hasText: 'Desk' });
	await expect(row.getByText(longDay(addDays(f.today, 170)), { exact: true })).toBeVisible();
	await expect(row.getByText(/^Short /)).toBeVisible();

	const deposit = figure(page, 'Savings deposit');
	await expect(deposit.getByText('None', { exact: true })).toBeVisible();
	await deposit.getByRole('button', { name: 'Change' }).click();
	const popup = page.getByRole('dialog', { name: 'Savings deposit' });
	await expect(popup.getByLabel('From account').locator('option:checked')).toHaveText('Everyday');
	// An empty amount is a problem while there is no deposit to remove.
	await popup.getByRole('button', { name: 'Save deposit' }).click();
	await expect(popup.getByLabel('Amount each finance day')).toBeFocused();
	await popup.getByLabel('Amount each finance day').fill('100');
	await popup.getByRole('button', { name: 'Save deposit' }).click();
	await expect(popup).toBeHidden();
	await expect(deposit.getByText('$100.00', { exact: true })).toBeVisible();
	await expect(deposit.getByText('from Everyday')).toBeVisible();
	await expect(row.getByText('Covered', { exact: true })).toBeVisible();

	await row.getByRole('link', { name: 'Desk' }).click();
	await expect(cover.getByText('Covered', { exact: true })).toBeVisible();

	// Account History names both, and a cleared amount removes the deposit.
	await page.goto(`/accounts/${savings}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account History' }).click();
	const history = page.getByRole('dialog', { name: 'Account History' });
	await expect(history.getByText('Savings deposit').first()).toBeVisible();
	await page.keyboard.press('Escape');
	await deposit.getByRole('button', { name: 'Change' }).click();
	await popup.getByLabel('Amount each finance day').fill('');
	// Someone else who can edit the account removed it in the meantime.
	const gone = await page.request.delete(`/api/v1/accounts/${savings}/savings-deposit`, {
		headers: origin
	});
	expect(gone.ok()).toBe(true);
	await popup.getByRole('button', { name: 'Remove deposit' }).click();
	await expect(popup).toBeHidden();
	await expect(deposit.getByText('None', { exact: true })).toBeVisible();
	await expect(row.getByText(/^Short /)).toBeVisible();
});

test('a promotion asks which savings account pays it off', async ({ page }, info) => {
	const f = await family(page, info, 'Payoff account');
	await f.account('Rainy day', 'savings', 10000);
	await f.account('Holiday', 'savings', 90000);
	const desk = await f.promotion('Desk', 50000);

	await page.goto(`/accounts/${desk}`);
	const cover = figure(page, 'Savings cover');
	await expect(cover.getByText('Pick an account', { exact: true })).toBeVisible();
	const prompt = page
		.locator('.prompt')
		.filter({ hasText: 'Pick the savings account that pays this off' });
	await prompt.getByRole('button', { name: 'Pick an account' }).click();
	const popup = page.getByRole('dialog', { name: 'Payoff account' });
	await popup.getByRole('button', { name: 'Save payoff account' }).click();
	await expect(popup.getByText('Choose an account.')).toBeVisible();
	await popup.getByLabel('Payoff account', { exact: true }).selectOption({ label: 'Holiday' });
	await popup.getByRole('button', { name: 'Save payoff account' }).click();
	await expect(popup).toBeHidden();
	await expect(prompt).toHaveCount(0);
	await expect(cover.getByText('Covered', { exact: true })).toBeVisible();
	await expect(cover.getByText('from Holiday', { exact: true })).toBeVisible();
	// The prompt is gone with the button that had the focus.
	await expect(page.getByRole('heading', { level: 1, name: 'Desk' })).toBeFocused();

	// The details name it and change it.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Details', exact: true }).click();
	const details = page.getByRole('dialog', { name: 'Details' });
	await expect(details.getByRole('definition').filter({ hasText: 'Holiday' })).toBeVisible();
	await details.getByRole('button', { name: 'Edit details' }).click();
	await expect(
		details.getByLabel('Payoff account', { exact: true }).locator('option:checked')
	).toHaveText('Holiday');
	await details.getByLabel('Payoff account', { exact: true }).selectOption({ label: 'Rainy day' });
	// When only the payoff account fails, the message names it.
	await page.route('**/payoff-account', (route) => route.abort());
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details.getByRole('alert')).toHaveText(
		'The payoff account could not be saved. Try again.'
	);
	await page.unroute('**/payoff-account');
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details.getByRole('definition').filter({ hasText: 'Rainy day' })).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(cover.getByText('from Rainy day', { exact: true })).toBeVisible();
});

test('a card promotion asks for its own payoff account', async ({ page }, info) => {
	const f = await family(page, info, 'Card payoff account');
	await f.account('Rainy day', 'savings', 10000);
	await f.account('Holiday', 'savings', 900000);
	const card = await f.account('Store card', 'card', -130000);
	await f.put(`/accounts/${card}/details`, {
		dueDay: dayOf(addDays(f.today, 10)),
		rateBp: 2499,
		minPaymentCents: 3500
	});
	for (const name of ['Sofa', 'Laptop'])
		await ok(
			await page.request.post(`/api/v1/accounts/${card}/promotions`, {
				headers: origin,
				data: {
					name,
					balanceCents: 50000,
					paymentCents: 1000,
					endOn: addDays(f.today, 200),
					postRateBp: 2699,
					purchaseOn: addDays(f.today, -100),
					purchaseCents: 60000,
					payoffDays: 30
				}
			})
		);

	await page.goto(`/accounts/${card}?tab=promotions`);
	const sofa = page.getByRole('region', { name: 'Payoff plan: Sofa' });
	const laptop = page.getByRole('region', { name: 'Payoff plan: Laptop' });
	const cover = (plan: typeof sofa) => plan.locator('.row').filter({ hasText: 'Savings cover' });
	await expect(cover(sofa).getByText('Pick an account')).toBeVisible();
	await sofa.getByRole('button', { name: 'Pick an account' }).click();
	const popup = sofa.getByRole('dialog', { name: 'Payoff account' });
	await popup.getByLabel('Payoff account', { exact: true }).selectOption({ label: 'Holiday' });
	await popup.getByRole('button', { name: 'Save payoff account' }).click();
	await expect(cover(sofa)).toContainText('Covered');
	await expect(cover(sofa)).toContainText('from Holiday');
	await expect(cover(laptop)).toContainText('Pick an account');
	await expect(sofa.getByRole('heading', { name: 'Sofa' })).toBeFocused();

	// Edit promotion has the choice too. A refusal shows at the field and keeps the form.
	await laptop.getByRole('button', { name: 'Edit promotion Laptop' }).click();
	await laptop
		.getByRole('combobox', { name: 'Payoff account' })
		.selectOption({ label: 'Rainy day' });
	await page.route('**/payoff-account', (route) =>
		route.fulfill({
			status: 422,
			contentType: 'application/problem+json',
			json: {
				title: 'Unprocessable Entity',
				status: 422,
				detail: 'Choose another account.',
				field: 'payoffAccountId'
			}
		})
	);
	await laptop.getByRole('button', { name: 'Save promotion' }).click();
	await expect(laptop.getByText('Choose another account.')).toBeVisible();
	await expect(laptop.getByRole('combobox', { name: 'Payoff account' })).toBeFocused();
	await page.unroute('**/payoff-account');
	await page.route('**/payoff-account', (route) =>
		route.fulfill({
			status: 403,
			contentType: 'application/problem+json',
			json: { title: 'Forbidden', status: 403, detail: 'Your rights do not allow this.' }
		})
	);
	await laptop.getByRole('button', { name: 'Save promotion' }).click();
	await expect(laptop.getByRole('alert')).toHaveText(
		'The payoff account could not be saved. Your rights do not allow this.'
	);
	await page.unroute('**/payoff-account');
	await laptop.getByRole('button', { name: 'Save promotion' }).click();
	await expect(laptop.getByRole('combobox', { name: 'Payoff account' })).toHaveCount(0);
	await expect(cover(laptop)).toContainText('from Rainy day');
});

test('a deposit is ticked on the finance day, and the tick is undone', async ({ page }, info) => {
	const f = await family(page, info, 'Deposit step');
	await f.financeDays();
	const everyday = await f.account('Everyday', 'checking', 300000);
	const savings = await f.account('Rainy day', 'savings', 10000);
	await f.deposit(savings, everyday, 20000);

	const after = figure(page, 'Balance after allocation').locator('p.value');
	await page.goto('/overview');
	await expect(after).toHaveText('$2,900.00');
	const allocated = page.getByRole('region', { name: 'Allocated on finance day' });
	const line = allocated.getByRole('row').filter({ hasText: 'Rainy day' });
	await expect(line).toContainText('from Everyday');
	await expect(line.locator('.amt')).toHaveText('$200');

	await page.goto('/finance-day');
	const steps = page.getByRole('region', { name: 'Savings deposits' });
	const step = steps.getByRole('row').filter({ hasText: 'Move $200.00 to Rainy day' });
	await expect(step).toContainText('from Everyday');
	// A refusal keeps the row and its button.
	await page.route('**/savings-deposit/done', (route) =>
		route.fulfill({
			status: 409,
			contentType: 'application/problem+json',
			json: { title: 'Conflict', status: 409, detail: 'This deposit does not count now.' }
		})
	);
	await step.getByRole('button', { name: /^Done/ }).click();
	await expect(step.getByRole('alert')).toHaveText('This deposit does not count now.');
	await page.unroute('**/savings-deposit/done');
	await step.getByRole('button', { name: /^Done/ }).click();
	// Undo looks like the Done it replaces.
	await expect(step.getByRole('button', { name: /^Undo/ })).toHaveClass(/secondary/);

	await page.goto('/overview');
	await expect(after).toHaveText('$3,100.00');
	await expect(line).toContainText('Done');

	await page.goto('/finance-day');
	await step.getByRole('button', { name: /^Undo/ }).click();
	await expect(step.getByRole('button', { name: /^Done/ })).toBeVisible();
	await page.goto('/overview');
	await expect(after).toHaveText('$2,900.00');

	// Once a part arrived, the step says what is still to move.
	await f.entry(savings, 5000, 'Transfer in');
	await page.goto('/finance-day');
	const rest = steps.getByRole('row').filter({ hasText: 'Move $150.00 to Rainy day' });
	await expect(rest).toContainText('$150.00 of $200.00 left');

	// Once the money arrived, the step says so and a tick changes nothing.
	await f.put(`/accounts/${savings}/savings-deposit/done`, { done: true });
	await f.entry(savings, 20000, 'Transfer in');
	await page.goto('/finance-day');
	await expect(step).toContainText('Arrived');
	await expect(step.getByRole('button')).toHaveCount(0);

	// The next finance day lists the deposit without a button.
	await page.goto('/finance-day');
	await page.getByRole('link', { name: /^Later finance day/ }).click();
	await expect(step).toBeVisible();
	await expect(steps.getByRole('button', { name: /^(Done|Undo)/ })).toHaveCount(0);
});

test('a suggestion to raise a deposit is accepted', async ({ page }, info) => {
	const f = await family(page, info, 'Raise accepted');
	await f.financeDays();
	const everyday = await f.account('Everyday', 'checking', 300000);
	const savings = await f.account('Rainy day', 'savings', 10000);
	await f.promotion('Desk', 50000);
	await f.deposit(savings, everyday, 500);

	await page.goto('/suggestions');
	const warnings = page.getByRole('region', { name: 'Warnings' });
	const item = warnings.locator('.prompt').filter({ hasText: 'Raise the Rainy day deposit to $' });
	await expect(item).toContainText(/deposit to \$\d+\.00 to cover 1 promotion\./);

	// A From account that the server refuses opens the form, with the problem at it.
	const path = `**/accounts/${savings}/savings-deposit`;
	await page.route(path, (route) =>
		route.fulfill({
			status: 422,
			contentType: 'application/problem+json',
			json: {
				title: 'Unprocessable Entity',
				status: 422,
				detail: 'Choose another account.',
				field: 'fromAccountId'
			}
		})
	);
	await item.getByRole('button', { name: 'Accept' }).click();
	const popup = page.getByRole('dialog', { name: 'Savings deposit' });
	await expect(popup.getByText('Choose another account.')).toBeVisible();
	await expect(popup.getByLabel('From account')).toBeFocused();
	await expect(popup.getByLabel('Amount each finance day')).toHaveValue(/^\d+\.00$/);
	await page.keyboard.press('Escape');
	await page.unroute(path);

	await item.getByRole('button', { name: 'Accept' }).click();
	await expect(item).toHaveCount(0);
	await page.goto(`/accounts/${savings}`);
	await expect(
		page.getByRole('region', { name: 'Pays off' }).getByText('Covered', { exact: true })
	).toBeVisible();
});

test('a first deposit is accepted in its form', async ({ page }, info) => {
	const f = await family(page, info, 'First deposit');
	await f.financeDays();
	await f.account('Everyday', 'checking', 300000);
	const savings = await f.account('Rainy day', 'savings', 10000);
	await f.promotion('Desk', 50000);

	await page.goto('/suggestions');
	const item = page.locator('.prompt').filter({ hasText: 'Set a Rainy day deposit of $' });
	await item.getByRole('button', { name: 'Accept' }).click();
	const popup = page.getByRole('dialog', { name: 'Savings deposit' });
	await expect(popup.getByLabel('From account').locator('option:checked')).toHaveText('Everyday');
	await popup.getByRole('button', { name: 'Save deposit' }).click();
	await expect(popup).toBeHidden();
	await expect(item).toHaveCount(0);
	await page.goto(`/accounts/${savings}`);
	await expect(figure(page, 'Savings deposit').getByText('from Everyday')).toBeVisible();
});

test('a raise and a shortfall are dismissed', async ({ page }, info) => {
	const f = await family(page, info, 'Deposit dismissed');
	const savings = await f.account('Rainy day', 'savings', 10000);
	const everyday = await f.account('Everyday', 'checking', 300000);
	await f.promotion('Desk', 50000);

	// Without finance days no deposit can help, so the shortfall warns.
	await page.goto('/suggestions');
	const warnings = page.getByRole('region', { name: 'Warnings' });
	const short = warnings.locator('.prompt').filter({ hasText: 'Rainy day is $' });
	await expect(short).toHaveCount(1);
	await expect(
		short.getByText(/^Rainy day is \$[\d,.]+ short of the Desk payoff on .+\.$/)
	).toBeVisible();
	await short.getByRole('link', { name: /Rainy day is \$/ }).click();
	await expect(page).toHaveURL(new RegExp(`/accounts/${savings}$`));

	// Dismiss says so while it saves, then the warning leaves.
	await page.goto('/suggestions');
	let release = () => {};
	const held = new Promise<void>((r) => (release = r));
	await page.route('**/api/v1/savings-coverage/dismiss', async (route) => {
		await held;
		await route.continue();
	});
	await short.getByRole('button', { name: 'Dismiss' }).click();
	await expect(short.getByRole('button', { name: 'Dismissing' })).toBeDisabled();
	release();
	await expect(short).toHaveCount(0);

	// A deposit without finance days says what makes it count.
	await f.deposit(savings, everyday, 500);
	await page.goto(`/accounts/${savings}`);
	const prompt = page
		.locator('.prompt')
		.filter({ hasText: 'Set your finance days to count this deposit' });
	await prompt.getByRole('button', { name: 'Set finance days' }).click();
	await expect(page).toHaveURL(/\/profile/);

	await f.financeDays();
	await page.goto('/suggestions');
	const raise = warnings.locator('.prompt').filter({ hasText: 'Raise the Rainy day deposit' });
	await raise.getByRole('button', { name: 'Dismiss' }).click();
	await expect(raise).toHaveCount(0);
	await page.reload();
	await expect(page.getByRole('heading', { level: 1, name: 'Suggestions' })).toBeVisible();
	await expect(raise).toHaveCount(0);
	await expect(short).toHaveCount(0);
});

test('savings cover says when it loads and when it fails', async ({ page }, info) => {
	const f = await family(page, info, 'Cover loading');
	await f.financeDays();
	await f.account('Everyday', 'checking', 300000);
	const savings = await f.account('Rainy day', 'savings', 10000);
	const desk = await f.promotion('Desk', 50000);
	const coverage = '**/api/v1/savings-coverage';
	/** Holds the answers of the next loads until it is called. */
	const hold = async () => {
		let release = () => {};
		const held = new Promise<void>((r) => (release = r));
		await page.route(coverage, async (route) => {
			await held;
			await route.continue();
		});
		return release;
	};

	let release = await hold();
	await page.goto(`/accounts/${desk}`);
	const cover = figure(page, 'Savings cover');
	await expect(cover.getByRole('status', { name: 'Loading' })).toBeVisible();
	release();
	await expect(cover.getByText(/^Short /)).toBeVisible();
	await expect(cover.getByText('Estimate', { exact: true })).toBeVisible();
	await page.unroute(coverage);

	release = await hold();
	await page.goto(`/accounts/${savings}`);
	// The transactions have a skeleton of their own.
	const loading = page.locator('.list').and(page.getByRole('status', { name: 'Loading' }));
	await expect(loading).toBeVisible();
	release();
	const pays = page.getByRole('region', { name: 'Pays off' });
	await expect(pays.getByText(/^Short /)).toBeVisible();
	await page.unroute(coverage);

	// The deposit is saved and the cover is not read: the old result does not stay.
	await page.route(coverage, (route) => route.abort());
	const deposit = figure(page, 'Savings deposit');
	await deposit.getByRole('button', { name: 'Change' }).click();
	const popup = page.getByRole('dialog', { name: 'Savings deposit' });
	await popup.getByLabel('Amount each finance day').fill('100');
	await popup.getByRole('button', { name: 'Save deposit' }).click();
	await expect(deposit.getByText('$100.00', { exact: true })).toBeVisible();
	await expect(page.getByText('The promotions it pays off could not be loaded.')).toBeVisible();
	await expect(pays).toHaveCount(0);
	await page.unroute(coverage);
	release = await hold();
	await page.getByRole('button', { name: 'Try again' }).click();
	await expect(loading).toBeVisible();
	release();
	await expect(pays.getByText('Covered', { exact: true })).toBeVisible();
});

test('an answered suggestion hands the focus on and stays away', async ({ page }, info) => {
	const f = await family(page, info, 'Answered');
	await f.financeDays();
	const rainy = await f.account('Rainy day', 'savings', 10000);
	const holiday = await f.account('Holiday', 'savings', 10000);
	const desk = await f.promotion('Desk', 50000);
	const lamp = await f.promotion('Lamp', 60000);
	await f.put(`/accounts/${desk}/payoff-account`, { payoffAccountId: rainy });
	await f.put(`/accounts/${lamp}/payoff-account`, { payoffAccountId: holiday });

	await page.goto('/suggestions');
	const items = page.locator('.prompt').filter({ hasText: / deposit of \$/ });
	await expect(items).toHaveCount(2);

	// The list read after the first answer comes after the one read after the second.
	let release = () => {};
	const held = new Promise<void>((r) => (release = r));
	let reads = 0;
	await page.route('**/api/v1/attention', async (route) => {
		const response = await route.fetch();
		if (++reads === 1) await held;
		await route.fulfill({ response });
	});
	await items.first().getByRole('button', { name: 'Dismiss' }).click();
	await expect(items).toHaveCount(1);
	await expect(items.getByRole('link').first()).toBeFocused();
	await expect.poll(() => reads).toBe(1);
	await items.getByRole('button', { name: 'Dismiss' }).click();
	await expect(items).toHaveCount(0);
	await expect(page.getByRole('heading', { level: 1, name: 'Suggestions' })).toBeFocused();
	await expect.poll(() => reads).toBe(2);
	const late = page.waitForResponse('**/api/v1/attention');
	release();
	await late;
	await page.evaluate(() => new Promise((r) => setTimeout(r, 200)));
	await expect(items).toHaveCount(0);
});

test('a payoff listed in the panel of its savings account is marked paid', async ({
	page,
	browser
}, info) => {
	const f = await family(page, info, 'Payoff panel');
	await f.financeDays();
	await f.account('Everyday', 'checking', 300000);
	await f.account('Rainy day', 'savings', 90000);
	const desk = await f.promotion('Desk', 50000, 3);
	const context = await browser.newContext();
	const partner = await context.newPage();
	await signInNew(partner, info, 'Payoff panel partner');
	const { person } = await ok<{ person: { id: number } }>(await partner.request.get('/api/v1/me'));
	await context.close();
	await f.put(`/accounts/${desk}/shares/${person.id}`, { rights: 'view' });

	// The promotion is shared and its savings account is not, so the payoff is in Personal.
	await page.goto('/finance-day');
	await expect(page.getByRole('link', { name: /^Shared with / })).toBeVisible();
	const row = page
		.getByRole('region', { name: 'Personal', exact: true })
		.getByRole('region', { name: 'Pay before the next finance day' })
		.getByRole('row')
		.filter({ hasText: 'Desk' });
	await expect(row).toContainText(`Payoff due ${longDay(addDays(f.today, 3))}`);

	// A new account has no past due dates, so the page is given the payoff as overdue.
	const was = addDays(f.today, -3);
	let handled = false;
	await page.route(new RegExp(`/accounts/${desk}/due(\\?|$)`), async (route) => {
		const response = await route.fetch();
		const due = (await response.json()) as { payoff: boolean }[];
		await route.fulfill({
			response,
			json: due.map((d) => (d.payoff ? { ...d, dueOn: was, overdue: !handled, handled } : d))
		});
	});
	await page.route(/\/handled\//, async (route) => {
		handled = true;
		await route.fulfill({ status: 204 });
	});
	await row.getByRole('link', { name: 'Desk' }).click();
	await expect(page).toHaveURL(new RegExp(`/accounts/${desk}`));
	await page
		.getByRole('navigation', { name: 'Account views' })
		.getByRole('link', { name: 'Amounts due' })
		.click();
	const payoff = page.getByRole('row').filter({ hasText: `Payoff due ${longDay(was)}` });
	await payoff.getByRole('button', { name: /^Actions for/ }).click();
	await page.getByRole('button', { name: 'Paid another way', exact: true }).click();
	await expect(payoff).toContainText('Paid another way');
});
