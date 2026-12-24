import type { APIRequestContext } from '@playwright/test';
import { expect, test } from './fixtures';
import { longDay, openRow, signInNew } from './helpers';
import { ok, origin } from './seed';

// The test signs in as a family member of its own, named for the test and
// the project, so its loan never meets another project's. page.route does
// not see requests the service worker answers, so the worker is kept out.
test.use({ serviceWorkers: 'block' });

/** The first of the month n months from the month of d. */
function firstOf(d: string, n: number): string {
	const [y, m] = d.split('-').map(Number) as [number, number];
	return new Date(Date.UTC(y, m - 1 + n, 1)).toISOString().slice(0, 10);
}

async function done(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<void> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
}

test("the loan page shows each payment's split", async ({ page }, info) => {
	await signInNew(page, info, 'Loan page');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));

	// Jordan's car loan: $1,200.00 borrowed at 12%, due on the 1st, first
	// paid four months ago. myFi has it from the middle of two months ago
	// owing $1,000.00, and two $150.00 payments since.
	const firstPaymentOn = firstOf(today, -4);
	const lastMonth = firstOf(today, -1);
	const thisMonth = firstOf(today, 0);
	const loan = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Car loan',
				kind: 'loan',
				startingBalanceCents: -100000,
				startingOn: firstOf(today, -2).slice(0, 8) + '15'
			}
		})
	);
	for (const on of [lastMonth, thisMonth]) {
		await done(
			await page.request.post(`/api/v1/accounts/${loan.id}/entries`, {
				headers: origin,
				data: { postedOn: on, amountCents: 15000, description: 'Loan payment' }
			})
		);
	}

	// Without details the page asks for them; the form opens in a popup.
	await page.goto(`/accounts/${loan.id}`);
	await page.getByRole('button', { name: 'Add details' }).click();
	const details = page.getByRole('dialog', { name: 'Details' });
	await details.getByLabel('Type').selectOption('Mortgage');
	await details.getByLabel('Due day').fill('1');
	await details.getByLabel('Interest rate').fill('12');
	await details.getByLabel('Payment', { exact: true }).fill('150');
	await details.getByLabel('Term', { exact: true }).fill('360');
	await details.getByLabel('Original amount').fill('1200');
	await details.getByLabel('First payment date').fill(firstPaymentOn);
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(details).toBeHidden();
	const about = page.getByRole('list', { name: 'About this account' }).getByRole('listitem');
	await expect(about).toHaveText(['Mortgage', 'Manual'], { useInnerText: true });

	// The key figures, in order, each with its note.
	const figures = page.getByRole('list', { name: 'Key figures' });
	await expect(figures.getByRole('term')).toHaveText([
		'Owed',
		'Next payment',
		'Rate',
		'Paid off',
		'Interest'
	]);
	await expect(figures.getByText('of $1,200.00 borrowed')).toBeVisible();
	await expect(figures.getByText('$150.00', { exact: true })).toBeVisible();
	await expect(figures.getByText('12%', { exact: true })).toBeVisible();
	await expect(figures.getByText('360 months')).toBeVisible();

	// The latest payment's split, with a label for each part; no escrow yet.
	const latest = page.getByRole('region', { name: `Latest payment, ${longDay(thisMonth)}` });
	await expect(latest.getByText('$150.00', { exact: true })).toBeVisible();
	const legend = latest.getByRole('listitem');
	await expect(legend.filter({ hasText: /^Principal \$\d+\.\d{2}$/ })).toBeVisible();
	await expect(legend.filter({ hasText: /^Interest \$\d+\.\d{2}$/ })).toBeVisible();
	await expect(legend.filter({ hasText: /^Escrow / })).toHaveCount(0);

	// Escrow is set from the menu, with a loading state, and the split shows it.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Escrow', exact: true }).click();
	const escrow = page.getByRole('dialog', { name: 'Escrow' });
	await expect(escrow.getByText('No escrow.')).toBeVisible();
	let release = () => {};
	const held = new Promise<void>((r) => (release = r));
	await page.route('**/api/v1/accounts/*/escrow/*', async (route) => {
		await held;
		await route.continue();
	});
	await escrow.getByLabel('From payment date').fill(firstPaymentOn);
	await escrow.getByLabel('Escrow each payment').fill('50');
	await escrow.getByRole('button', { name: 'Save escrow' }).click();
	await expect(escrow.getByRole('button', { name: 'Saving' })).toBeDisabled();
	release();
	await expect(
		escrow.getByRole('listitem').filter({ hasText: `From ${longDay(firstPaymentOn)}` })
	).toContainText('$50.00');
	await page.keyboard.press('Escape');
	await expect(legend.filter({ hasText: /^Escrow \$50\.00$/ })).toBeVisible();

	// Schedule: the whole-loan chart and one table of every payment, past
	// and to come, with an Escrow column now that there is escrow.
	const tabs = page.getByRole('navigation', { name: 'Account views' });
	await tabs.getByRole('link', { name: 'Schedule' }).click();
	await expect(page).toHaveURL(/[?&]tab=schedule/);
	const schedule = page.getByRole('region', { name: 'Schedule' });
	const columns = schedule.locator('g.col');
	await expect(columns.first()).toBeAttached();
	const before = await columns.count();
	const table = schedule.getByRole('table');
	await expect(table.getByRole('columnheader', { name: 'Escrow' })).toBeVisible();
	await expect(table.getByRole('rowheader', { name: longDay(lastMonth) })).toBeVisible();
	await expect(table.locator('tbody tr')).toHaveCount(before);

	// Pay faster or save: an extra amount and a savings rate set both sides
	// against each other, and its chart redraws for the shorter loan.
	await tabs.getByRole('link', { name: 'Pay faster or save' }).click();
	const faster = page.getByRole('region', { name: 'Pay faster or save' });
	const fasterColumns = faster.locator('g.col');
	await expect(fasterColumns).toHaveCount(before);
	const whatIf = (u: URL) => u.pathname.endsWith('/loan') && u.searchParams.has('extraCents');
	const extras: string[] = [];
	page.on('request', (r) => {
		const u = new URL(r.url());
		if (whatIf(u)) extras.push(u.searchParams.get('extraCents') ?? '');
	});
	let releaseWhatIf = () => {};
	const whatIfHeld = new Promise<void>((r) => (releaseWhatIf = r));
	await page.route(whatIf, async (route) => {
		await whatIfHeld;
		await route.continue();
	});
	// No savings account here: the rate is typed, with no account list.
	await expect(faster.getByRole('combobox', { name: 'Savings account' })).toHaveCount(0);
	// The slider moves in $5 steps and fills the amount.
	const slider = faster.getByLabel('Slide the extra amount');
	await expect(slider).toHaveAttribute('step', '5');
	await slider.fill('100');
	await expect(faster.getByLabel('Extra each month')).toHaveValue('100.00');
	await faster.getByLabel('Savings rate').fill('4');
	const loading = faster.getByRole('status', { name: 'Loading' });
	await expect(loading).toBeVisible();
	releaseWhatIf();
	await expect(loading).toHaveCount(0);
	const fast = faster.getByRole('region', { name: 'Pay faster', exact: true });
	const save = faster.getByRole('region', { name: 'Save instead', exact: true });
	// Both sides stand on the day paying faster ends the loan: savings less
	// what is still owed.
	await expect(fast.getByText(/^Savings less owed on /)).toBeVisible();
	await expect(save.getByText(/^Savings less owed on /)).toBeVisible();
	await expect(save.locator('.total strong')).toHaveText(/^-?\$[\d,]+\.\d{2}$/);
	await expect(fast.getByRole('definition').first()).toHaveText('$0.00');
	await expect(save.getByRole('definition').first()).toHaveText(/^\$[\d,]+\.\d{2}$/);
	// The side that leaves more says by how much, and the panel has no Estimate tags.
	await expect(faster.getByText(/^\$[\d,]+\.\d{2} more$/)).toHaveCount(1);
	await expect(faster.getByText('Estimate', { exact: true })).toHaveCount(0);
	await expect.poll(() => fasterColumns.count()).toBeLessThan(before);

	// An amount that does not parse clears the old answer and the chart.
	await faster.getByLabel('Extra each month').fill('abc');
	await expect(faster.getByText('Enter an amount like 12.50.')).toBeVisible();
	await expect(fast).toHaveCount(0);
	await expect.poll(() => fasterColumns.count()).toBe(before);

	// An extra of 0 is no what-if, and is never sent.
	await faster.getByLabel('Extra each month').fill('0');
	await expect(fast).toHaveCount(0);
	await expect(faster.getByText('Enter an amount like 12.50.')).toHaveCount(0);
	expect(extras).not.toContain('0');

	// Back returns to the tab before.
	await page.goBack();
	await expect(page).toHaveURL(/[?&]tab=schedule/);
	await expect(schedule).toBeVisible();
});

test('the loan tabs keep the account loaded and fall back to Transactions', async ({
	page
}, info) => {
	await signInNew(page, info, 'Loan tabs');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const loan = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Tab loan', kind: 'loan', startingBalanceCents: -100000, startingOn: today }
		})
	);
	await done(
		await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
			headers: origin,
			data: { loanType: 'auto', dueDay: 1, rateBp: 1200, paymentCents: 15000, termMonths: 12 }
		})
	);

	// An unknown tab shows Transactions.
	await page.goto(`/accounts/${loan.id}?tab=nope`);
	const tabs = page.getByRole('navigation', { name: 'Account views' });
	await expect(tabs.getByRole('link', { name: 'Transactions' })).toHaveAttribute(
		'aria-current',
		'page'
	);
	await expect(page.getByRole('region', { name: 'Transactions' })).toBeVisible();

	// Changing tabs reads no account again.
	const reads: string[] = [];
	page.on('request', (r) => {
		if (new URL(r.url()).pathname === `/api/v1/accounts/${loan.id}`) reads.push(r.url());
	});
	for (const name of ['Amounts due', 'Schedule', 'Pay faster or save', 'Transactions']) {
		await tabs.getByRole('link', { name }).click();
		await expect(page.getByRole('region', { name })).toBeVisible();
	}
	expect(reads).toHaveLength(0);

	// An auto loan has no Escrow in its menu; a mortgage does.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await expect(page.getByRole('button', { name: 'Details', exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Escrow', exact: true })).toHaveCount(0);
	await page.keyboard.press('Escape');
	await done(
		await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
			headers: origin,
			data: { loanType: 'mortgage', dueDay: 1, rateBp: 1200, paymentCents: 15000, termMonths: 12 }
		})
	);
	await page.reload();
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Escrow', exact: true }).click();
	await expect(
		page.getByRole('dialog', { name: 'Escrow' }).getByLabel('Escrow each payment')
	).toBeVisible();
});

test('a long loan fits a phone', async ({ page }, info) => {
	test.skip(!info.project.name.startsWith('phone'), 'checks the phone width');
	await signInNew(page, info, 'Loan width');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const loan = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'A very long loan name that goes on and on past the edge ok',
				kind: 'loan',
				startingBalanceCents: -123456789,
				startingOn: today
			}
		})
	);
	await done(
		await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
			headers: origin,
			data: { loanType: 'mortgage', dueDay: 1, rateBp: 650, paymentCents: 800000, termMonths: 360 }
		})
	);
	await page.goto(`/accounts/${loan.id}`);
	await expect(page.getByRole('list', { name: 'Key figures' })).toBeVisible();
	const wide = await page.evaluate(
		() => document.documentElement.scrollWidth - document.documentElement.clientWidth
	);
	expect(wide).toBe(0);
});

test('a viewer sees escrow only when the loan has it', async ({ page, browser }, info) => {
	await signInNew(page, info, 'Loan escrow owner');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const viewerContext = await browser.newContext();
	try {
		const viewer = await viewerContext.newPage();
		await signInNew(viewer, info, 'Loan escrow viewer');
		const self = await ok<{ person: { id: number } }>(await viewer.request.get('/api/v1/me'));

		// The owner's mortgage, with details and no escrow, shared with view rights.
		const loan = await ok<{ id: number }>(
			await page.request.post('/api/v1/accounts', {
				headers: origin,
				data: {
					name: 'Boat loan',
					kind: 'loan',
					startingBalanceCents: -100000,
					startingOn: shiftDays(today, -70)
				}
			})
		);
		await done(
			await page.request.put(`/api/v1/accounts/${loan.id}/details`, {
				headers: origin,
				data: { loanType: 'mortgage', dueDay: 1, rateBp: 1200, paymentCents: 15000, termMonths: 12 }
			})
		);
		await done(
			await page.request.put(`/api/v1/accounts/${loan.id}/shares/${self.person.id}`, {
				headers: origin,
				data: { rights: 'view' }
			})
		);

		await ok(
			await page.request.post(`/api/v1/accounts/${loan.id}/entries`, {
				headers: origin,
				data: { postedOn: shiftDays(today, -3), amountCents: 15000, description: 'Boat payment' }
			})
		);
		const predicted = await ok<unknown[]>(
			await page.request.get(`/api/v1/accounts/${loan.id}/predictions`)
		);
		expect(predicted.length).toBeGreaterThan(0);

		// A viewer gets no edits: no +, no Account Settings, no prompt to
		// confirm balances, only comments in an open row, and without
		// escrow no Escrow item. Details stays, read-only.
		await viewer.goto(`/accounts/${loan.id}`);
		const list = viewer.getByRole('region', { name: 'Transactions' });
		await expect(list.locator('td.desc').getByText('Boat payment')).toBeVisible();
		await expect(viewer.getByText(/predicted balances? to confirm/)).toHaveCount(0);
		const opened = await openRow(list, 'Boat payment');
		await expect(opened.getByRole('region', { name: 'Comments' })).toBeVisible();
		await expect(opened.getByRole('group', { name: 'Actions' })).toHaveCount(0);
		await expect(viewer.getByRole('list', { name: 'Key figures' })).toBeVisible();
		await expect(viewer.getByRole('button', { name: /^Add an? / })).toHaveCount(0);
		await viewer.getByRole('button', { name: 'Account menu' }).click();
		await expect(viewer.getByRole('button', { name: 'Account Settings' })).toHaveCount(0);
		await expect(viewer.getByRole('button', { name: 'Escrow', exact: true })).toHaveCount(0);
		await viewer.getByRole('button', { name: 'Details', exact: true }).click();
		const details = viewer.getByRole('dialog', { name: 'Details' });
		await expect(details.getByText('1st of each month', { exact: true })).toBeVisible();
		await expect(details.getByRole('button', { name: /^Edit/ })).toHaveCount(0);
		await viewer.keyboard.press('Escape');

		// With escrow the viewer reads it, with no controls to change it.
		await done(
			await page.request.put(`/api/v1/accounts/${loan.id}/escrow/${today}`, {
				headers: origin,
				data: { amountCents: 5000 }
			})
		);
		await viewer.reload();
		await viewer.getByRole('button', { name: 'Account menu' }).click();
		await viewer.getByRole('button', { name: 'Escrow', exact: true }).click();
		const escrow = viewer.getByRole('dialog', { name: 'Escrow' });
		await expect(escrow.getByRole('listitem')).toContainText('$50.00');
		await expect(escrow.getByRole('button', { name: /escrow/i })).toHaveCount(0);
		await expect(escrow.getByLabel('Escrow each payment')).toHaveCount(0);
	} finally {
		await viewerContext.close();
	}
});

/** The ISO date n days after d (n may be negative). */
function shiftDays(d: string, n: number): string {
	const t = new Date(`${d}T00:00:00Z`);
	t.setUTCDate(t.getUTCDate() + n);
	return t.toISOString().slice(0, 10);
}
