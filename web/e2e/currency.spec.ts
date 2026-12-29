import type { Locator } from '@playwright/test';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { ok, origin } from './seed';

// The test signs in as a family member of its own, named for the test and the
// project. The service worker is kept out, so page.route sees every request.
test.use({ serviceWorkers: 'block' });

function addDays(d: string, n: number): string {
	const t = new Date(`${d}T00:00:00Z`);
	t.setUTCDate(t.getUTCDate() + n);
	return t.toISOString().slice(0, 10);
}

/** Checks that what a person sees names euros, and no dollars. */
async function inEuros(shown: Locator): Promise<void> {
	await expect(shown).toContainText('EUR');
	await expect(shown).not.toContainText('$');
}

test('an account in another currency shows no dollars', async ({ page }, info) => {
	await signInNew(page, info, 'Euro accounts');
	const { today } = await ok<{ today: string }>(await page.request.get('/api/v1/me'));
	const send = async (method: 'post' | 'put', path: string, data: object) => {
		const res = await page.request[method](`/api/v1${path}`, { headers: origin, data });
		expect(res.ok(), `${path} answered ${res.status()}: ${await res.text()}`).toBe(true);
		return res;
	};
	const add = async (name: string, kind: string, startingBalanceCents: number) =>
		ok<{ id: number }>(
			await send('post', '/accounts', {
				name,
				kind,
				startingBalanceCents,
				startingOn: addDays(today, -70)
			})
		);
	const dueDay = Number(addDays(today, 10).slice(8));
	const loan = await add('Lisbon loan', 'loan', -1000000);
	await send('put', `/accounts/${loan.id}/details`, {
		dueDay,
		rateBp: 600,
		paymentCents: 20000,
		originalCents: 1200000,
		firstPaymentOn: addDays(today, -200),
		termMonths: 72,
		loanType: 'mortgage'
	});
	await send('put', `/accounts/${loan.id}/escrow/${addDays(today, -200)}`, { amountCents: 5000 });
	await send('post', `/accounts/${loan.id}/entries`, {
		postedOn: addDays(today, -20),
		amountCents: 20000,
		description: 'Loan payment'
	});
	// Part of the payment due is paid.
	const checking = await add('Lisbon checking', 'checking', 100000);
	const part = await ok<{ id: number }>(
		await send('post', `/accounts/${checking.id}/entries`, {
			postedOn: today,
			amountCents: -5000,
			description: 'Part of the payment'
		})
	);
	await send('post', `/transactions/${part.id}/links`, {
		kind: 'payment',
		targetAccountId: loan.id
	});
	const card = await add('Lisbon card', 'card', -130000);
	await send('put', `/accounts/${card.id}/details`, {
		dueDay,
		rateBp: 2499,
		minPaymentBp: 200,
		minPaymentFloorCents: 2500
	});
	const charge = async (description: string) =>
		(
			await ok<{ id: number }>(
				await send('post', `/accounts/${card.id}/entries`, {
					postedOn: addDays(today, -30),
					amountCents: -60000,
					description
				})
			)
		).id;
	await send('post', `/accounts/${card.id}/promotions`, {
		transactionId: await charge('Sofa'),
		name: 'Sofa',
		endOn: addDays(today, 200),
		paymentCents: 5000,
		postPromoRateBp: 2699,
		balanceCents: 60000,
		payoffDays: 30
	});
	await charge('Chair');
	const promotion = await add('Lisbon furnace', 'promotion', -300000);
	await send('put', `/accounts/${promotion.id}/details`, {
		dueDay,
		rateBp: 0,
		paymentCents: 10000,
		promoEndOn: addDays(today, 40),
		postPromoRateBp: 2999,
		purchaseOn: addDays(today, -300),
		purchaseCents: 400000,
		payoffDays: 30
	});
	// The bank sets an account's currency, so the answers are changed here.
	await page.route(/\/api\/v1\/accounts(\/\d+)?(\?.*)?$/, async (route) => {
		if (route.request().method() !== 'GET') return route.fallback();
		const response = await route.fetch();
		const got = (await response.json()) as object | object[];
		const euro = (a: object) => ({ ...a, currency: 'EUR' });
		await route.fulfill({ response, json: Array.isArray(got) ? got.map(euro) : euro(got) });
	});

	const main = page.getByRole('main');
	const menu = async (name: string) => {
		await page.getByRole('button', { name: 'Account menu' }).click();
		await page.getByRole('button', { name, exact: true }).click();
		return page.getByRole('dialog', { name, exact: true });
	};

	await page.goto(`/accounts/${loan.id}?tab=due`);
	await expect(main.getByRole('cell', { name: '200 EUR' }).first()).toBeVisible();
	await expect(main.getByRole('cell', { name: /50 EUR paid/ })).toBeVisible();
	await inEuros(main);
	await page.goto(`/accounts/${loan.id}?tab=schedule`);
	await expect(main.getByRole('table', { name: 'Every payment of the loan' })).toBeVisible();
	await inEuros(main);
	await page.goto(`/accounts/${loan.id}?tab=compare`);
	await main.getByLabel('Extra each month').fill('100');
	await main.getByLabel('Savings rate (APY)').fill('4');
	await expect(main.getByRole('heading', { name: 'Save instead' })).toBeVisible();
	await inEuros(main);
	await page.goto(`/accounts/${loan.id}`);
	await inEuros(await menu('Escrow'));
	await page.goto(`/accounts/${loan.id}`);
	await main.getByRole('button', { name: 'Review' }).click();
	const predictions = page.getByRole('dialog', { name: 'Predictions' });
	await predictions.getByRole('button', { name: 'Adjust' }).first().click();
	await inEuros(predictions);
	await page.goto(`/accounts/${loan.id}`);
	const details = await menu('Details');
	await inEuros(details);
	await details.getByRole('button', { name: 'Edit details' }).click();
	await inEuros(details);

	await page.goto(`/accounts/${card.id}?tab=due`);
	await main
		.getByRole('button', { name: /^Actions for Due/ })
		.last()
		.click();
	await page.getByRole('button', { name: 'Plan a payment' }).click();
	const planned = main.getByLabel('Planned payment');
	await planned.fill('70');
	await inEuros(main);
	await main.getByRole('button', { name: 'Save' }).click();
	await expect(main.getByText('Planned payment 70 EUR')).toBeVisible();
	await page.goto(`/accounts/${card.id}?tab=promotions`);
	await main.getByRole('button', { name: 'Edit promotion Sofa' }).click();
	await inEuros(main);
	await page.goto(`/accounts/${card.id}`);
	await page
		.getByRole('row')
		.filter({ hasText: 'Chair' })
		.getByRole('button', { name: 'Mark transaction as a promotional purchase' })
		.click();
	await inEuros(page.getByRole('dialog', { name: 'Promotional purchase' }));

	await page.goto(`/accounts/${promotion.id}?tab=plan`);
	await expect(main.getByText('Back-interest')).toBeVisible();
	await inEuros(main);
});
