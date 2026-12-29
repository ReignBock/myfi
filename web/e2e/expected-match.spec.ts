import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { changeLine } from './history';
import { longDay, openRow, rowBelow, signInNew, transactionRow } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as someone new, named for the test and the project, and
// connects the fake Bridge, so its synced accounts are its own. The seed's
// Bills Checking holds two charges posted two days ago: STATE AUTO INS for
// $1,284.00 and CITY UTILITIES for $45.30. A bill due on the same day
// links to its charge on its own.

type Account = { id: number; name: string };
type Transaction = { id: number; postedOn: string; amountCents: number; description: string };

/** The same day a year later; Feb 29 becomes Feb 28. */
function nextYear(d: string): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	const dd = m === 2 && day === 29 ? 28 : day;
	return `${y + 1}-${String(m).padStart(2, '0')}-${String(dd).padStart(2, '0')}`;
}

/**
 * Connects the signed-in person to the fake Bridge, syncs, and returns
 * Bills Checking with the seeded charge of the given amount.
 */
async function billsCharge(
	page: Page,
	amountCents: number
): Promise<{ account: Account; charge: Transaction }> {
	const token = await (await page.request.get(`${simplefinURL}/setup-token`)).text();
	const conn = await ok<{ id: number }>(
		await page.request.post('/api/v1/connections', { headers: origin, data: { setupToken: token } })
	);
	await ok(await page.request.post(`/api/v1/connections/${conn.id}/sync`, { headers: origin }));
	const accounts = await ok<Account[]>(await page.request.get('/api/v1/accounts?view=mine'));
	const account = accounts.find((a) => a.name === 'Bills Checking')!;
	const page1 = await ok<{ transactions: Transaction[] }>(
		await page.request.get(`/api/v1/accounts/${account.id}/transactions`)
	);
	const charge = page1.transactions.find((t) => t.amountCents === amountCents)!;
	expect(charge, `no seeded charge of ${amountCents}`).toBeTruthy();
	return { account, charge };
}

/** Makes the charge's day a finance day, so step 3 of today's screen holds it. */
async function financeDayOn(request: APIRequestContext, day: string) {
	await ok(
		await request.put('/api/v1/me/finance-days', {
			headers: origin,
			data: { days: [Number(day.slice(8, 10))] }
		})
	);
}

async function addBill(
	request: APIRequestContext,
	paidFromAccountId: number,
	bill: { firstOn: string; expectedCents: number; name: string; repeat: string }
) {
	await ok(
		await request.post('/api/v1/bills', {
			headers: origin,
			data: { ...bill, paidFromAccountId }
		})
	);
}

function stepThree(page: Page) {
	return page
		.getByRole('region', { name: 'Personal', exact: true })
		.getByRole('region', { name: 'Pay before the next finance day' });
}

test('a different amount waits for one answer', async ({ page }, info) => {
	const who = await signInNew(page, info, 'Match different');
	const { account, charge } = await billsCharge(page, -128400);
	await financeDayOn(page.request, charge.postedOn);
	await addBill(page.request, account.id, {
		firstOn: charge.postedOn,
		expectedCents: 120000,
		name: 'Car insurance',
		repeat: 'yearly'
	});

	// Step 3 shows the expected and paid amounts, the difference, and that
	// myFi matched it.
	await page.goto('/finance-day');
	const row = stepThree(page).getByRole('row').filter({ hasText: 'Car insurance' });
	// Linked to names the bank's charge, with Undo link beside it.
	await expect(row.getByRole('term')).toHaveText(['Linked to', 'Expected', 'Paid', 'Difference']);
	const figures = row.getByRole('definition');
	await expect(figures).toHaveText([
		new RegExp(`^${charge.description}`),
		'$1,200.00',
		'$1,284.00',
		'$84.00 more than expected'
	]);
	await expect(
		figures.first().getByRole('button', { name: 'Undo link Car insurance' })
	).toBeVisible();
	await expect(row.getByText('Automatic', { exact: true })).toBeVisible();
	await expect(row.getByRole('button', { name: 'Undo link Car insurance' })).toBeVisible();

	// One answer settles it: Expect or Keep next year's amount. There is no
	// separate Got it, and no note to write.
	await expect(row.getByRole('button', { name: /^Got it/ })).toHaveCount(0);
	await expect(row.getByLabel(/Note/)).toHaveCount(0);
	const answer = row.getByRole('group', { name: "Next year's Car insurance:" });
	await expect(answer.getByRole('button', { name: 'Expect $1,284.00' })).toBeVisible();
	await answer.getByRole('button', { name: 'Keep $1,200.00' }).click();
	await expect(answer).toHaveCount(0);
	await expect(row.getByRole('button', { name: /^(Expect|Keep|Got it|Undo link)/ })).toHaveCount(0);
	await expect(figures.nth(3)).toBeFocused();

	// The account screen shows the charge by its bill's name,
	// answered, so with no "!". Opened, it shows the match and the bank's
	// description. The next one is due in a year, with its amount kept.
	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const paidOn = `Car insurance, ${longDay(charge.postedOn)}`;
	await expect(
		transactionRow(list, paidOn).getByRole('img', { name: 'Needs your answer' })
	).toHaveCount(0);
	const match = await openRow(list, paidOn);
	await expect(match.getByRole('term')).toContainText([
		'Linked to',
		'Actual description',
		'Expected',
		'Paid',
		'Difference'
	]);
	await expect(match.getByRole('definition')).toContainText([
		/^Car insurance/,
		charge.description,
		'$1,200.00',
		'$1,284.00',
		'$84.00 more than expected'
	]);
	// The charge's own line says what it is linked as: Bill, then
	// Automatic. The Linked to line holds only the name.
	const line = transactionRow(list, paidOn);
	await expect(match.getByRole('button', { name: 'Bill', exact: true })).toHaveCount(0);
	await line.getByRole('button', { name: 'Bill', exact: true }).click();
	await expect(page.getByRole('tooltip')).toHaveText(
		'This transaction pays a bill. The bill takes its amount.'
	);
	await page.keyboard.press('Escape');
	await line.getByRole('button', { name: 'Automatic', exact: true }).click();
	await expect(page.getByRole('tooltip')).toHaveText(
		'myFi made this link on its own, because the transaction fit. You can undo it from the transaction.'
	);
	await page.keyboard.press('Escape');
	const yearly = (on: string) =>
		list
			.getByRole('row')
			.filter({ hasText: 'Car insurance' })
			.filter({ hasText: longDay(on) })
			.filter({ has: page.getByText('Expected', { exact: true }) });
	const moved = yearly(nextYear(charge.postedOn));
	await expect(moved).toBeVisible();
	await expect(moved.getByText('-$1,200', { exact: true })).toBeVisible();
	await expect(moved.getByText('Every year', { exact: true })).toBeVisible();

	// History, from the account menu, says who matched it and each answer, in words.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account History', exact: true }).click();
	const history = page.getByRole('region', { name: 'Account History' });
	await expect(
		changeLine(history, `Linked ${charge.description} Bill payment`).first()
	).toContainText('myFi');
	await expect(changeLine(history, 'Confirmed Different amount')).toContainText(who);
	await expect(changeLine(history, 'Confirmed Expected amount')).toContainText('-$1,200');

	await page.keyboard.press('Escape');

	// Undo link, on the Linked to line, leaves the due date unpaid again. The row's actions
	// have no second one.
	await expect(match.getByRole('button', { name: /^Got it/ })).toHaveCount(0);
	await expect(match.getByRole('group', { name: 'Actions' })).toHaveCount(0);
	await match.getByRole('button', { name: `Undo link ${charge.description}` }).click();
	await expect(yearly(charge.postedOn)).toBeVisible();
	await expect(moved).toBeVisible();
	await expect(list.getByText('Linked to', { exact: true })).toHaveCount(0);
	// The charge, by its own description again, goes back to Suggestions:
	// the "!" returns and its open row offers the suggestion.
	const charged = transactionRow(list, charge.description);
	await expect(charged.getByRole('img', { name: 'Needs your answer' })).toBeVisible();
	await expect(
		rowBelow(charged).getByRole('button', { name: 'Accept Bill: Car insurance' })
	).toBeVisible();
});

test('a paid match needs no tap', async ({ page }, info) => {
	await signInNew(page, info, 'Match paid');
	const { account, charge } = await billsCharge(page, -4530);
	await financeDayOn(page.request, charge.postedOn);
	await addBill(page.request, account.id, {
		firstOn: charge.postedOn,
		expectedCents: 4500,
		name: 'Water',
		repeat: 'never'
	});

	// Within 1%: paid, with both amounts and nothing to answer.
	await page.goto('/finance-day');
	const row = stepThree(page).getByRole('row').filter({ hasText: 'Water' });
	await expect(row.getByRole('definition')).toHaveText([
		new RegExp(`^${charge.description}`),
		'$45.00',
		'$45.30',
		'Paid as expected'
	]);
	await expect(row.getByText('Automatic', { exact: true })).toBeVisible();
	await expect(row.getByRole('button', { name: /^(Expect|Keep|Got it|Undo link)/ })).toHaveCount(0);

	// The account screen has nothing waiting on it, and offers Undo link on
	// the Linked to line; why it differs goes in a comment.
	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	await expect(
		transactionRow(list, 'Water').getByRole('img', { name: 'Needs your answer' })
	).toHaveCount(0);
	const menu = await openRow(list, 'Water');
	await expect(menu.getByText('Paid as expected', { exact: true })).toBeVisible();
	await expect(menu.getByRole('button', { name: /^Got it/ })).toHaveCount(0);
	const matchedTo = menu
		.getByRole('term')
		.filter({ hasText: 'Linked to' })
		.locator('xpath=following-sibling::dd[1]');
	await expect(
		matchedTo.getByRole('button', { name: `Undo link ${charge.description}` })
	).toBeVisible();

	// Its tip tells what Undo link does, with the names in colour: on hover,
	// or from the "?" on a touch screen.
	const undo = matchedTo.getByRole('button', { name: `Undo link ${charge.description}` });
	const about = menu.getByRole('button', { name: 'About Undo link' });
	const tip = page.getByRole('tooltip');
	const said = `Removes the link between ${charge.description} and the bill Water.`;
	if (info.project.name.startsWith('desktop')) {
		await expect(about).toBeHidden();
		await undo.hover();
		await expect(tip).toHaveText(said);
		await page.mouse.move(0, 0);
		await expect(tip).toBeHidden();
		await undo.hover();
	} else {
		await about.click();
		await expect(about).toHaveAttribute('aria-expanded', 'true');
	}
	await expect(tip).toHaveText(said);
	expect((await tip.textContent())?.trim()).toBe(said);
	const color = (l: Locator) => l.evaluate((e) => getComputedStyle(e).color);
	const value = tip.locator('.value').first();
	await expect(value).toHaveText(charge.description);
	expect(await color(value)).not.toBe(await color(tip));
	// Escape closes the tip and leaves the row open.
	if (info.project.name.startsWith('desktop')) await page.mouse.move(0, 0);
	else await page.keyboard.press('Escape');
	await expect(tip).toBeHidden();
	await expect(menu.getByRole('button', { name: /^Undo link/ })).toBeVisible();
});

test('Got it on a one-off match keeps the focus on its row', async ({ page }, info) => {
	await signInNew(page, info, 'Match one-off');
	const { account, charge } = await billsCharge(page, -4530);
	await addBill(page.request, account.id, {
		firstOn: charge.postedOn,
		expectedCents: 4000,
		name: 'Water',
		repeat: 'never'
	});

	// A one-off match has no amount to choose, so it asks for Got it; the
	// focus then moves to the difference.
	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	// More than 1% off: the row shows the warning triangle until Got it.
	const needs = transactionRow(list, 'Water').getByRole('img', { name: 'Needs your answer' });
	await expect(needs).toBeVisible();

	// Suggestions lists it as a warning, and Review opens the row.
	await page.goto('/suggestions');
	const warning = page
		.getByRole('region', { name: 'Warnings' })
		.locator('.prompt')
		.filter({ hasText: 'Water was $45.30, not $40 as expected' });
	await warning.getByRole('link', { name: 'Review', exact: true }).click();
	await page.waitForURL((u) => u.pathname === `/accounts/${account.id}` && u.search === '');
	const match = rowBelow(transactionRow(list, 'Water'));
	const amounts = match.getByText('$5.30 more than expected', { exact: true });
	await expect(amounts).toBeVisible();
	await match.getByRole('button', { name: `Got it ${charge.description}` }).click();
	await expect(list.getByRole('button', { name: /^Got it/ })).toHaveCount(0);
	await expect(amounts).toBeFocused();
	await expect(needs).toHaveCount(0);
});

test('the picker offers the other side of a payment added manually first', async ({
	page
}, info) => {
	await signInNew(page, info, 'Other side');
	const { account, charge } = await billsCharge(page, -4530);
	const card = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Store card',
				kind: 'card',
				startingBalanceCents: -90000,
				startingOn: `${Number(charge.postedOn.slice(0, 4)) - 1}${charge.postedOn.slice(4, 8)}01`
			}
		})
	);
	await ok(
		await page.request.post(`/api/v1/accounts/${card.id}/entries`, {
			headers: origin,
			data: {
				postedOn: charge.postedOn,
				amountCents: 4400,
				description: 'To the store',
				otherAccountId: account.id
			}
		})
	);

	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const below = await openRow(list, charge.description);
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(
		below.getByRole('group', { name: 'Link to' }).getByRole('radio').first()
	).toBeChecked();
	await expect(below.getByLabel('An expected transaction')).toBeChecked();
	await expect(below.getByLabel('Expected transaction', { exact: true })).toContainText(
		/^\s*To the store, .*, \$44\s*$/
	);
	await below.getByRole('button', { name: 'Link', exact: true }).click();
	await expect(below.getByRole('group', { name: 'Link to' })).toHaveCount(0);

	// The money counts once, with the bank's amount.
	const paid = await ok<{ balanceCents: number }>(
		await page.request.get(`/api/v1/accounts/${card.id}`)
	);
	expect(paid.balanceCents).toBe(-85470);
});
