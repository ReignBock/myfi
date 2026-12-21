import type { APIRequestContext } from '@playwright/test';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { ok, origin } from './seed';

// The test signs in as a family member of its own, named for the test and
// the project, so its loan never meets another project's. page.route does
// not see requests the service worker answers, so the worker is kept out.
test.use({ serviceWorkers: 'block' });

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** "2026-12-01" as the page shows it with its year: "Dec 1, 2026". */
function longDay(d: string): string {
	const [, m, day] = d.split('-').map(Number) as [number, number, number];
	return `${months[m - 1]} ${day}, ${d.slice(0, 4)}`;
}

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

	// The details take the start of the loan.
	await page.goto(`/accounts/${loan.id}`);
	const section = page.getByRole('region', { name: 'Loan', exact: true });
	await expect(section.getByText("Add the details to see each payment's split")).toBeVisible();
	const details = page.getByRole('region', { name: 'Details' });
	await details.getByRole('button', { name: 'Edit details' }).click();
	await details.getByLabel('Type').selectOption('Mortgage');
	await details.getByLabel('Due day').fill('1');
	await details.getByLabel('Interest rate').fill('12');
	await details.getByLabel('Payment', { exact: true }).fill('150');
	await details.getByLabel('Term in months').fill('360');
	await details.getByLabel('Original amount').fill('1200');
	await details.getByLabel('First payment date').fill(firstPaymentOn);
	await details.getByRole('button', { name: 'Save details' }).click();
	await expect(
		details.getByText(`Borrowed $1,200.00, first payment ${longDay(firstPaymentOn)}.`)
	).toBeVisible();

	// The latest payment's split, with a label for each part; no escrow yet.
	await expect(
		section.getByRole('heading', { name: `Latest payment: $150.00 on ${longDay(thisMonth)}` })
	).toBeVisible();
	// The legend under the latest bar names each part with its amount.
	const legend = section.getByRole('listitem').filter({ hasNotText: /,/ });
	await expect(legend.filter({ hasText: /^Principal \$\d+\.\d{2}$/ })).toBeVisible();
	await expect(legend.filter({ hasText: /^Interest \$\d+\.\d{2}$/ })).toBeVisible();
	await expect(legend.filter({ hasText: /^Escrow / })).toHaveCount(0);
	const earlier = section.getByRole('list', { name: 'Earlier payments' });
	await expect(earlier.getByText(longDay(lastMonth))).toBeVisible();
	await expect(earlier.getByRole('img').first()).toHaveAttribute('aria-label', /^Principal \$/);
	const interest = page.getByRole('region', { name: 'Interest', exact: true });
	await expect(interest.getByText(/Paid so far: \$[\d,]+\.\d{2}/)).toBeVisible();
	await expect(interest.getByText(/Still to come/)).toBeVisible();

	// The escrow editor saves with a loading state, and the split shows escrow.
	const escrow = page.getByRole('region', { name: 'Escrow' });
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
	await expect(escrow.getByText(`From ${longDay(firstPaymentOn)}`, { exact: true })).toBeVisible();
	await expect(
		escrow.getByRole('listitem').filter({ hasText: `From ${longDay(firstPaymentOn)}` })
	).toContainText('$50.00');
	await expect(escrow.getByRole('button', { name: 'Save escrow' })).toBeEnabled();
	await expect(legend.filter({ hasText: /^Escrow \$50\.00$/ })).toBeVisible();

	// An extra amount and a savings rate show both sides, and the whole-loan
	// chart redraws for the shorter loan.
	const schedule = page.getByRole('region', { name: 'Whole loan' });
	const columns = schedule.locator('g.col');
	await expect(columns.first()).toBeAttached();
	const before = await columns.count();
	const faster = page.getByRole('region', { name: 'Pay faster or save?' });
	const whatIf = (u: URL) => u.pathname.endsWith('/loan') && u.searchParams.has('extraCents');
	const extras: string[] = [];
	page.on('request', (r) => {
		const u = new URL(r.url());
		if (whatIf(u)) extras.push(u.searchParams.get('extraCents') ?? '');
	});
	// While the what-if loads, the chart says it is updating.
	let releaseWhatIf = () => {};
	const whatIfHeld = new Promise<void>((r) => (releaseWhatIf = r));
	await page.route(whatIf, async (route) => {
		await whatIfHeld;
		await route.continue();
	});
	await faster.getByLabel('Extra each month').fill('100');
	await faster.getByLabel('Savings rate').fill('4');
	await expect(schedule.getByRole('status')).toHaveText('Updating the chart.');
	releaseWhatIf();
	await expect(schedule.getByRole('status')).toHaveCount(0);
	const fast = faster.getByRole('region', { name: 'Pay faster', exact: true });
	const save = faster.getByRole('region', { name: 'Save instead', exact: true });
	await expect(
		fast.getByText(/^Saves \$[\d,]+\.\d{2} in interest\. Paid off .*Estimate$/)
	).toBeVisible();
	await expect(fast.getByText(/In savings by .*: \$[\d,]+\.\d{2}/)).toBeVisible();
	await expect(save.getByText(/In savings by .*: \$[\d,]+\.\d{2}/)).toBeVisible();
	await expect(faster.getByText(/leaves? .* in savings by .*Estimate$/)).toBeVisible();
	await expect(schedule.getByText('With $100.00 extra each month.')).toBeVisible();
	await expect.poll(() => columns.count()).toBeLessThan(before);

	// An amount that does not parse clears the old answer and the chart.
	await faster.getByLabel('Extra each month').fill('abc');
	await expect(faster.getByText('Enter an amount like 12.50.')).toBeVisible();
	await expect(fast).toHaveCount(0);
	await expect(schedule.getByText(/extra each month/)).toHaveCount(0);
	await expect.poll(() => columns.count()).toBe(before);

	// An extra of 0 is no what-if, and is never sent.
	await faster.getByLabel('Extra each month').fill('100');
	await expect(fast).toBeVisible();
	await faster.getByLabel('Extra each month').fill('0');
	await expect(fast).toHaveCount(0);
	await expect(faster.getByText('Enter an amount like 12.50.')).toHaveCount(0);
	await expect(schedule.getByText(/extra each month/)).toHaveCount(0);
	await expect.poll(() => columns.count()).toBe(before);
	expect(extras).not.toContain('0');

	// Back to $100.00 for the table below.
	await faster.getByLabel('Extra each month').fill('100');
	await expect(schedule.getByText('With $100.00 extra each month.')).toBeVisible();

	// The chart is also a table of every payment.
	await schedule.getByRole('button', { name: 'Show as table' }).click();
	const table = schedule.getByRole('table');
	await expect(table.getByRole('rowheader', { name: longDay(thisMonth) })).toBeVisible();
	await expect(table.locator('tbody tr')).toHaveCount(await columns.count());
});

test('a viewer sees escrow only when the loan has it', async ({ page, browser }, info) => {
	await signInNew(page, info, 'Loan escrow owner');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const viewerContext = await browser.newContext();
	try {
		const viewer = await viewerContext.newPage();
		await signInNew(viewer, info, 'Loan escrow viewer');
		const self = await ok<{ person: { id: number } }>(await viewer.request.get('/api/v1/me'));

		// The owner's loan, with details and no escrow, shared with view rights.
		const loan = await ok<{ id: number }>(
			await page.request.post('/api/v1/accounts', {
				headers: origin,
				data: { name: 'Boat loan', kind: 'loan', startingBalanceCents: -100000, startingOn: today }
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

		// Without escrow the viewer sees no Escrow card at all.
		await viewer.goto(`/accounts/${loan.id}`);
		await expect(viewer.getByRole('region', { name: 'Whole loan' })).toBeVisible();
		await expect(viewer.getByRole('region', { name: 'Escrow' })).toHaveCount(0);

		// With escrow the viewer reads it, with no controls to change it.
		await done(
			await page.request.put(`/api/v1/accounts/${loan.id}/escrow/${today}`, {
				headers: origin,
				data: { amountCents: 5000 }
			})
		);
		await viewer.reload();
		const escrow = viewer.getByRole('region', { name: 'Escrow' });
		await expect(escrow.getByRole('listitem')).toContainText('$50.00');
		await expect(escrow.getByRole('button')).toHaveCount(0);
		await expect(escrow.getByLabel('Escrow each payment')).toHaveCount(0);
	} finally {
		await viewerContext.close();
	}
});
