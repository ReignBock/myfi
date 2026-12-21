import type { APIRequestContext } from '@playwright/test';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { ok, origin } from './seed';

// The test signs in as a family member of its own, named for the test and
// the project, so its accounts, finance days and warnings never meet
// another project's.

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** "2026-12-04" as the page shows it by default: "Dec 4, 2026". */
function longDay(d: string): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return `${months[m - 1]} ${day}, ${y}`;
}

function addDays(d: string, n: number): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1, day + n)).toISOString().slice(0, 10);
}

const dayOf = (d: string) => Number(d.slice(8, 10));

async function done(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<void> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
}

test('a promotion warns before its payoff date', async ({ page }, info) => {
	await signInNew(page, info, 'Promotion payoff');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	await done(
		await page.request.put('/api/v1/me/finance-days', {
			headers: origin,
			data: { days: [dayOf(today)] }
		})
	);
	await ok(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: {
				name: 'Bills checking',
				kind: 'checking',
				startingBalanceCents: 500000,
				startingOn: today
			}
		})
	);
	const card = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Store card', kind: 'card', startingBalanceCents: -130000, startingOn: today }
		})
	);
	// The card is due ten days on, so no payment falls before the payoff date.
	await done(
		await page.request.put(`/api/v1/accounts/${card.id}/details`, {
			headers: origin,
			data: { dueDay: dayOf(addDays(today, 10)), rateBp: 2499, minPaymentCents: 3500 }
		})
	);

	// Jordan's promotion ends in 78 days and is paid off 75 days before: in
	// three days. The warning starts 30 days before that, so it shows today.
	const endOn = addDays(today, 78);
	const payoffOn = addDays(today, 3);
	await page.goto(`/accounts/${card.id}`);
	await page.getByRole('button', { name: 'Account menu' }).click();
	await page.getByRole('button', { name: 'Details', exact: true }).click();
	const details = page.getByRole('dialog', { name: 'Details' }).getByRole('region', {
		name: 'Details'
	});
	await details.getByRole('button', { name: 'Add a promotion' }).click();
	await details.getByLabel('Promotion name').fill('Sofa');
	await details.getByLabel('Purchase date').fill(addDays(today, -300));
	await details.getByLabel('End date').fill(endOn);
	await details.getByLabel('Payment each due date').fill('50');
	await details.getByLabel('Rate after it ends').fill('26.99');
	await details.getByLabel('Still owed today').fill('1300');
	await details.getByLabel('Purchase amount').fill('3000');
	await details.getByLabel('Pay off this many days before the end').fill('75');
	await details.getByLabel("Lender's back-interest figure").fill('2429.10');
	await details.getByRole('button', { name: 'Add promotion' }).click();
	await expect(
		details.getByText('Purchase $3,000. Pay off 75 days before the end.', { exact: false })
	).toBeVisible();

	// The card's Promotions tab shows the plan card.
	await page.keyboard.press('Escape');
	await expect(details).toBeHidden();
	await page
		.getByRole('navigation', { name: 'Account views' })
		.getByRole('link', { name: 'Promotions' })
		.click();
	const plan = page.getByRole('region', { name: 'Payoff plan: Sofa' });
	await expect(plan.getByText(longDay(endOn), { exact: true })).toBeVisible();
	await expect(plan.getByText(`${longDay(payoffOn)}, 75 days before the end`)).toBeVisible();
	await expect(plan.getByText('$1,300.00', { exact: true }).first()).toBeVisible();
	await expect(plan.getByText('From the lender', { exact: true })).toBeVisible();

	// The Overview shows the warning first, highlighted: above the balance and
	// its accounts, or beside them on its left on a wide screen.
	await page.goto('/overview');
	const warnings = page.getByRole('region', { name: '0% promotion warnings' });
	const accounts = page.getByRole('region', { name: 'Current balance', exact: true });
	await expect(warnings).toBeVisible();
	await expect(accounts).toBeVisible();
	const warningsBox = await warnings.boundingBox();
	const accountsBox = await accounts.boundingBox();
	const before =
		warningsBox!.y < accountsBox!.y ||
		(warningsBox!.y === accountsBox!.y && warningsBox!.x < accountsBox!.x);
	expect(before).toBe(true);
	await expect(page.locator('.grid > section').first()).toHaveAttribute(
		'aria-labelledby',
		'warnings-title'
	);
	const first = warnings.getByRole('listitem').first();
	await expect(first).toHaveClass(/\battention\b/);
	await expect(
		first.getByText(
			`Pay off $1,300.00 by ${longDay(payoffOn)}. If a balance is left on ${longDay(endOn)}, back-interest from the lender: $2,429.10.`
		)
	).toBeVisible();
	// Before the end date the warning cannot be dismissed.
	await expect(first.getByRole('button', { name: 'Dismiss' })).toHaveCount(0);

	// The promotion ends within 3 months: its own row under Critical Debt,
	// opening the card. The card's row owes what is left outside it.
	const critical = page.getByRole('region', { name: 'Critical Debt' });
	await expect(critical.getByRole('paragraph').first()).toHaveText('$1,300');
	const sofaRow = critical.getByRole('listitem').filter({ hasText: 'Sofa on Store card' });
	await expect(sofaRow.getByText('Owes $1,300', { exact: true })).toBeVisible();
	await expect(sofaRow.getByText(`0% promotion, ends ${longDay(endOn)}`)).toBeVisible();
	await expect(sofaRow.getByRole('link', { name: 'Sofa on Store card' })).toHaveAttribute(
		'href',
		`/accounts/${card.id}`
	);
	const cardRow = critical
		.getByRole('listitem')
		.filter({ has: page.getByRole('link', { name: 'Store card', exact: true }) });
	await expect(cardRow.getByText('Owes $0', { exact: true })).toBeVisible();
	await expect(page.getByRole('region', { name: 'Long Term Debt' })).toHaveCount(0);
	await first.getByRole('link', { name: /Sofa/ }).click();
	await expect(page).toHaveURL(new RegExp(`/accounts/${card.id}$`));

	// The finance day lists the payoff to pay before the next finance day.
	await page.goto('/finance-day');
	const step = page
		.getByRole('region', { name: 'Mine', exact: true })
		.getByRole('region', { name: '3. Pay before the next finance day' });
	await expect(
		step.getByText(`Sofa payoff due ${longDay(payoffOn)}`, { exact: false })
	).toBeVisible();
});
