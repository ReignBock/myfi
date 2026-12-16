import type { APIRequestContext } from '@playwright/test';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { ok, origin } from './seed';

// The test signs in as a family member of its own, named for the test and
// the project, so its savings and payoffs never meet another project's.
// page.route does not see requests the service worker answers, so the
// worker is kept out.
test.use({ serviceWorkers: 'block' });

function addDays(d: string, n: number): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1, day + n)).toISOString().slice(0, 10);
}

const dayOf = (d: string) => Number(d.slice(8, 10));

async function done(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<void> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
}

test('savings that fall short warn on the Overview', async ({ page }, info) => {
	await signInNew(page, info, 'Savings coverage');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const savings = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Rainy day', kind: 'savings', startingBalanceCents: 10000, startingOn: today }
		})
	);
	// $500.00 owed on a 0% promotion that ends in 200 days and is paid off 30
	// days before: far beyond the 30-day payoff warning, yet savings of
	// $100.00 fall short of it today.
	const desk = await ok<{ id: number }>(
		await page.request.post('/api/v1/accounts', {
			headers: origin,
			data: { name: 'Desk', kind: 'promotion', startingBalanceCents: -50000, startingOn: today }
		})
	);
	await done(
		await page.request.put(`/api/v1/accounts/${desk.id}/details`, {
			headers: origin,
			data: {
				dueDay: dayOf(addDays(today, 10)),
				rateBp: 0,
				paymentCents: 1000,
				promoEndOn: addDays(today, 200),
				postPromoRateBp: 2499,
				purchaseOn: addDays(today, -100),
				purchaseCents: 60000,
				payoffDays: 30
			}
		})
	);

	// The Overview lists the shortfall in the warnings card, highlighted.
	await page.goto('/overview');
	const warnings = page.getByRole('region', { name: '0% promotion warnings' });
	const item = warnings.getByRole('listitem').filter({ hasText: 'Savings are $' });
	await expect(item).toHaveCount(1);
	await expect(item).toHaveClass(/\battention\b/);
	await expect(item.getByText(/^Savings are \$[\d,.]+ short of the Desk payoff on /)).toBeVisible();

	// It opens the savings account, which lists the payoff as short.
	await item.getByRole('link', { name: /Savings are \$/ }).click();
	await expect(page).toHaveURL(new RegExp(`/accounts/${savings.id}$`));
	const coverage = page.getByRole('region', { name: 'Do savings cover the 0% payoffs?' });
	await expect(
		coverage.getByText(
			"Payoffs in date order, each paid from what is left after the one before. Today's balance only."
		)
	).toBeVisible();
	const row = coverage.getByRole('listitem').filter({ hasText: 'Desk' });
	await expect(row.getByText(/^Short by \$[\d,.]+$/)).toBeVisible();
	await expect(coverage.getByText('Savings $100.00')).toBeVisible();

	// Dismiss hides the warning, with a loading state while it saves.
	await page.goto('/overview');
	let release = () => {};
	const held = new Promise<void>((r) => (release = r));
	await page.route('**/api/v1/savings-coverage/dismiss', async (route) => {
		await held;
		await route.continue();
	});
	await item.getByRole('button', { name: 'Dismiss' }).click();
	await expect(item.getByRole('button', { name: 'Dismissing' })).toBeDisabled();
	release();
	await expect(item).toHaveCount(0);
});
