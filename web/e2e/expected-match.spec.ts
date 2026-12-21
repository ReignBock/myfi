import type { APIRequestContext, Page } from '@playwright/test';
import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { longDay, rowBelow, signInNew, transactionRow } from './helpers';
import { ok, origin } from './seed';

// Each test signs in as someone new, named for the test and the project, and
// connects the fake Bridge, so its synced accounts are its own. The seed's
// Bills Checking holds two charges posted two days ago: STATE AUTO INS for
// $1,284.00 and CITY UTILITIES for $45.30. An expected transaction added for
// the same day matches its charge on its own.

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

async function addExpected(
	request: APIRequestContext,
	accountId: number,
	data: { postedOn: string; amountCents: number; description: string; repeat: string }
) {
	await ok(await request.post(`/api/v1/accounts/${accountId}/expected`, { headers: origin, data }));
}

function stepThree(page: Page) {
	return page
		.getByRole('region', { name: 'Mine', exact: true })
		.getByRole('region', { name: '3. Pay before the next finance day' });
}

test('a different amount waits for Got it', async ({ page }, info) => {
	const who = await signInNew(page, info, 'Match different');
	const { account, charge } = await billsCharge(page, -128400);
	await financeDayOn(page.request, charge.postedOn);
	await addExpected(page.request, account.id, {
		postedOn: charge.postedOn,
		amountCents: -120000,
		description: 'Car insurance',
		repeat: 'yearly'
	});

	// Step 3 shows both amounts, the difference, and that myFi matched it.
	await page.goto('/finance-day');
	const row = stepThree(page).getByRole('listitem').filter({ hasText: 'Car insurance' });
	await expect(
		row.getByText('Paid $1,284.00, expected $1,200.00, $84.00 more', { exact: true })
	).toBeVisible();
	await expect(row.getByText('Automatic', { exact: true })).toBeVisible();
	await expect(row.getByRole('button', { name: 'Undo link Car insurance' })).toBeVisible();

	// Got it turns to the offer to change next year's amount.
	await row.getByRole('button', { name: 'Got it Car insurance' }).click();
	const question = row.getByText("Change next year's expected amount to $1,284.00?");
	await expect(question).toBeVisible();
	await expect(question).toBeFocused();
	await expect(row.getByRole('button', { name: 'Got it Car insurance' })).toHaveCount(0);
	await expect(row.getByRole('button', { name: 'Change to $1,284.00' })).toBeVisible();

	// Keep answers it, with a note, and the amount stays.
	await row.getByLabel('Note (optional)').fill('The rate went up.');
	await row.getByRole('button', { name: 'Keep $1,200.00' }).click();
	await expect(question).toHaveCount(0);
	await expect(row.getByText('Note: The rate went up.')).toBeVisible();
	await expect(row.getByRole('button')).toHaveCount(0);

	// The account screen shows the match on its charge. The expected
	// transaction moved on a year with its amount kept.
	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const match = rowBelow(transactionRow(list, charge.description));
	await expect(match.getByText('Expected transaction: Car insurance')).toBeVisible();
	await expect(
		match.getByText('Paid $1,284.00, expected $1,200.00, $84.00 more', { exact: true })
	).toBeVisible();
	await expect(match.getByText('Automatic', { exact: true })).toBeVisible();
	await expect(match.getByText('Note: The rate went up.')).toBeVisible();
	const yearly = (on: string) =>
		transactionRow(list, `Car insurance, ${longDay(on)}`).filter({
			has: page.getByText('Every year', { exact: true })
		});
	const moved = yearly(nextYear(charge.postedOn));
	await expect(moved).toBeVisible();
	await expect(moved.getByText('-$1,200', { exact: true })).toBeVisible();

	// History, from the account menu, says who matched it and each answer, in words.
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Account History', exact: true }).click();
	const history = page.getByRole('region', { name: 'Account History' });
	await expect(
		history.getByRole('heading', {
			name: 'myFi matched the expected "Car insurance" to a transaction'
		})
	).toBeVisible();
	await expect(
		history.getByRole('heading', { name: `${who} acknowledged a different amount` })
	).toBeVisible();
	await expect(
		history.getByRole('heading', { name: `${who} kept the expected amount` })
	).toBeVisible();
	await expect(history.getByText('Expected amount -$1,200', { exact: true })).toBeVisible();
	await expect(
		history.getByRole('heading', { name: `${who} added a note to a match` })
	).toBeVisible();

	await page.keyboard.press('Escape');

	// Undo link brings the expected transaction back to its date.
	await match.getByRole('button', { name: `Undo link ${charge.description}`, exact: true }).click();
	await expect(yearly(charge.postedOn)).toBeVisible();
	await expect(moved).toHaveCount(0);
	await expect(list.getByText('Expected transaction: Car insurance')).toHaveCount(0);
});

test('a paid match needs no tap', async ({ page }, info) => {
	await signInNew(page, info, 'Match paid');
	const { account, charge } = await billsCharge(page, -4530);
	await financeDayOn(page.request, charge.postedOn);
	await addExpected(page.request, account.id, {
		postedOn: charge.postedOn,
		amountCents: -4500,
		description: 'Water',
		repeat: 'none'
	});

	// Within 1%: paid, with both amounts and nothing to answer.
	await page.goto('/finance-day');
	const row = stepThree(page).getByRole('listitem').filter({ hasText: 'Water' });
	await expect(row.getByText('Paid $45.30, expected $45.00', { exact: true })).toBeVisible();
	await expect(row.getByText('Automatic', { exact: true })).toBeVisible();
	await expect(row.getByRole('button')).toHaveCount(0);

	// The account screen offers only Undo link and a note.
	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const match = rowBelow(transactionRow(list, charge.description));
	await expect(match.getByText('Paid $45.30, expected $45.00', { exact: true })).toBeVisible();
	await expect(
		match.getByRole('button', { name: `Undo link ${charge.description}`, exact: true })
	).toBeVisible();
	await expect(list.getByRole('button', { name: /^Got it/ })).toHaveCount(0);

	// A note saves.
	await match.getByRole('button', { name: `Add a note ${charge.description}` }).click();
	await match.getByLabel('Note', { exact: true }).fill('A little higher this month.');
	await match.getByRole('button', { name: 'Save note' }).click();
	await expect(match.getByText('Note: A little higher this month.')).toBeVisible();
});

test('Got it on a one-off match keeps the focus on its row', async ({ page }, info) => {
	await signInNew(page, info, 'Match one-off');
	const { account, charge } = await billsCharge(page, -4530);
	await addExpected(page.request, account.id, {
		postedOn: charge.postedOn,
		amountCents: -4000,
		description: 'Water',
		repeat: 'none'
	});

	// A one-off match has no offer after Got it: the focus moves to its amounts.
	await page.goto(`/accounts/${account.id}`);
	const list = page.getByRole('region', { name: 'Transactions' });
	const match = rowBelow(transactionRow(list, charge.description));
	const amounts = match.getByText('Paid $45.30, expected $40.00, $5.30 more', {
		exact: true
	});
	await expect(amounts).toBeVisible();
	await match.getByRole('button', { name: `Got it ${charge.description}` }).click();
	await expect(list.getByRole('button', { name: /^Got it/ })).toHaveCount(0);
	await expect(amounts).toBeFocused();
});
