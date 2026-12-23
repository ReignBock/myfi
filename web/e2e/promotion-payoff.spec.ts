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
	// The sofa is a charge on the card, from before it was added to myFi.
	await ok(
		await page.request.post(`/api/v1/accounts/${card.id}/entries`, {
			headers: origin,
			data: { postedOn: addDays(today, -300), amountCents: -300000, description: 'Sofa' }
		})
	);
	await page.goto(`/accounts/${card.id}`);
	const row = page.getByRole('row').filter({ hasText: 'Sofa' });
	const gift = row.getByRole('button', { name: 'Mark transaction as a promotional purchase' });
	await gift.hover();
	await expect(
		page.getByRole('tooltip', { name: 'Mark transaction as a promotional purchase' })
	).toBeVisible();
	await gift.click();
	const popup = page.getByRole('dialog', { name: 'Promotional purchase' });
	// The charge gives the purchase: it is shown, not asked for.
	await expect(popup.getByRole('definition').filter({ hasText: '$3,000' })).toBeVisible();
	await expect(popup.getByLabel('Purchase date')).toHaveCount(0);
	await expect(popup.getByLabel('Name')).toHaveValue('Sofa');
	await expect(popup.getByLabel('Still owed today')).toHaveValue('3000.00');
	// Each amount shows its unit in the field.
	const unit = (label: string) =>
		popup
			.locator('.field')
			.filter({ has: page.getByLabel(label) })
			.locator('.mark');
	await expect(unit('Payment each due date')).toHaveText('$');
	await expect(unit('Still owed today')).toHaveText('$');
	await expect(unit('Rate after it ends')).toHaveText('%');
	// Payoff starts 30 days before the end; myFi estimates the back-interest.
	await expect(popup.getByLabel('Pay off before it ends')).toHaveValue('30');
	await expect(unit('Pay off before it ends')).toHaveText('days');
	await expect(popup.getByLabel(/back-interest/i)).toHaveCount(0);
	await popup.getByLabel('End date').fill(endOn);
	await popup.getByLabel('Payment each due date').fill('50');
	// A dollar field fills in the cents when it loses focus.
	await popup.getByLabel('Payment each due date').blur();
	await expect(popup.getByLabel('Payment each due date')).toHaveValue('50.00');
	await popup.getByLabel('Rate after it ends').fill('26.99');
	await popup.getByLabel('Still owed today').fill('1300');
	await popup.getByLabel('Pay off before it ends').fill('75');
	await popup.getByRole('button', { name: 'Save promotion' }).click();
	await expect(popup).toBeHidden();
	// The charge is tagged and offers the gift no more.
	await expect(row.getByText('Promotion', { exact: true })).toBeVisible();
	await expect(gift).toHaveCount(0);

	// The card's Promotions tab shows the plan card.
	await page
		.getByRole('navigation', { name: 'Account views' })
		.getByRole('link', { name: 'Promotions' })
		.click();
	const plan = page.getByRole('region', { name: 'Payoff plan: Sofa' });
	await expect(plan.getByText(longDay(endOn), { exact: true })).toBeVisible();
	await expect(plan.getByText(`${longDay(payoffOn)}, 75 days before the end`)).toBeVisible();
	await expect(plan.getByText('$1,300.00', { exact: true }).first()).toBeVisible();
	await expect(
		plan.locator('.row').filter({ hasText: 'Back-interest' }).getByText('Estimate', { exact: true })
	).toBeVisible();
	await expect(
		plan.getByText(`${longDay(addDays(today, -300))} for $3,000`, { exact: true })
	).toBeVisible();
	// Edit promotion sits on the plan, not in Details.
	await plan.getByRole('button', { name: 'Edit promotion Sofa' }).click();
	await expect(plan.getByLabel('Name')).toHaveValue('Sofa');
	await expect(plan.getByLabel('Pay off before it ends')).toHaveValue('75');
	await plan.getByRole('button', { name: 'Cancel' }).click();
	await expect(plan.getByLabel('Pay off before it ends')).toHaveCount(0);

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
	const first = warnings.locator('.prompt').first();
	await expect(first).not.toHaveClass(/\bquiet\b/);
	await expect(
		first.getByText(
			new RegExp(
				`Pay off \\$1,300\\.00 by ${longDay(payoffOn)}\\. If a balance is left on ${longDay(endOn)}, back-interest is about \\$[\\d,]+\\.\\d{2}\\.`
			)
		)
	).toBeVisible();
	// Before the end date the warning cannot be dismissed.
	await expect(first.getByRole('button', { name: 'Dismiss' })).toHaveCount(0);

	// The promotion ends within 3 months: its own row under Critical Debt,
	// opening the card. The card's row owes what is left outside it.
	const critical = page.getByRole('region', { name: 'Critical Debt' });
	await expect(critical.locator('thead th.amt')).toHaveText('-$1,300');
	const sofaRow = critical.getByRole('row').filter({ hasText: 'Sofa on Store card' });
	await expect(sofaRow.getByText('-$1,300', { exact: true })).toBeVisible();
	await expect(sofaRow.getByText(`0% promotion, ends ${longDay(endOn)}`)).toBeVisible();
	await expect(sofaRow.getByRole('link', { name: 'Sofa on Store card' })).toHaveAttribute(
		'href',
		`/accounts/${card.id}`
	);
	const cardRow = critical
		.getByRole('row')
		.filter({ has: page.getByRole('link', { name: 'Store card', exact: true }) });
	await expect(cardRow.getByText('$0', { exact: true })).toBeVisible();
	await expect(page.getByRole('region', { name: 'Long Term Debt' })).toHaveCount(0);
	await first.getByRole('link', { name: /Sofa/ }).click();
	await expect(page).toHaveURL(new RegExp(`/accounts/${card.id}$`));

	// The finance day lists the payoff to pay before the next finance day.
	await page.goto('/finance-day');
	const step = page
		.getByRole('region', { name: 'Personal', exact: true })
		.getByRole('region', { name: 'Pay before the next finance day' });
	await expect(
		step.getByText(`Sofa payoff due ${longDay(payoffOn)}`, { exact: false })
	).toBeVisible();

	// Renaming the promotion names it everywhere.
	await page.goto(`/accounts/${card.id}?tab=promotions`);
	await page
		.getByRole('region', { name: 'Payoff plan: Sofa' })
		.getByRole('button', { name: 'Edit promotion Sofa' })
		.click();
	await page.getByLabel('Name').fill('Living room sofa');
	await page.getByRole('button', { name: 'Save promotion' }).click();
	await expect(page.getByRole('region', { name: 'Payoff plan: Living room sofa' })).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Living room sofa' })).toBeVisible();
});
