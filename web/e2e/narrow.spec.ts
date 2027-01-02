import type { APIRequestContext, Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { openRow, signIn, signInNew } from './helpers';
import { ok, origin } from './seed';

// Long names and amounts on narrow screens, also just wide enough for the
// sidebar. The width is set here, so one phone and one desktop project cover it.
test.beforeEach(() => {
	test.skip(!test.info().project.name.endsWith('dark'), 'the colours do not change the width');
});

const longName = 'WWW.EXAMPLESUMMERHOUSE.COM insurance';

async function add(request: APIRequestContext, path: string, data: object) {
	return ok<{ id: number }>(await request.post(`/api/v1${path}`, { headers: origin, data }));
}

async function todayOf(request: APIRequestContext): Promise<string> {
	return (await ok<{ today: string }>(await request.get('/api/v1/me'))).today;
}

function addAccount(
	request: APIRequestContext,
	name: string,
	kind: string,
	cents: number,
	on: string
) {
	return add(request, '/accounts', {
		name,
		kind,
		startingBalanceCents: cents,
		startingOn: on
	});
}

/** How far the page reaches past the screen's right edge. */
function past(page: Page): Promise<number> {
	return page.evaluate(
		() => document.documentElement.scrollWidth - document.documentElement.clientWidth
	);
}

/** Checks that the open popup is on the screen, and that nothing in it is cut off. */
async function popupFits(page: Page, what: string) {
	const popup = page.locator('dialog[open]');
	await expect(popup).toBeVisible();
	const box = (await popup.boundingBox())!;
	const width = await page.evaluate(() => document.documentElement.clientWidth);
	expect.soft(box.x, `${what}: left`).toBeGreaterThanOrEqual(0);
	expect.soft(box.x + box.width, `${what}: right`).toBeLessThanOrEqual(width);
	const cut = await popup.locator('.scroll').evaluate((e) => e.scrollWidth - e.clientWidth);
	expect.soft(cut, `${what}: cut off`).toBeLessThanOrEqual(0);
	return box;
}

/** Someone with finance days, a long bill, long pay and a long transaction in one account. */
async function household(page: Page) {
	const request = page.request;
	const today = await todayOf(request);
	const cash = await addAccount(request, 'Household everyday checking', 'checking', 1234567, today);
	await ok(
		await request.put('/api/v1/me/finance-days', {
			headers: origin,
			data: { days: [Number(today.slice(8))] }
		})
	);
	const bill = await add(request, '/bills', {
		name: longName,
		expectedCents: 1234567,
		repeat: 'monthly',
		firstOn: today,
		paidFromAccountId: cash.id
	});
	await add(request, `/accounts/${cash.id}/entries`, {
		postedOn: today,
		amountCents: -1234567,
		description: 'PAYPAL*EXAMPLESTREAMINGCOMPANY'
	});
	await add(request, `/accounts/${cash.id}/pay-sources`, {
		name: 'EXAMPLEMANUFACTURINGCOMPANY salary',
		amountCents: 1234567,
		schedule: 'biweekly',
		startOn: today
	});
	return { today, cash, bill };
}

const widths = [320, 390, 768, 820, 1023, 1024];

test('long names stay on the screen', async ({ page }, info) => {
	await signInNew(page, info, 'Long names');
	const { cash, bill } = await household(page);
	const main = page.getByRole('main');
	const screens: [string, string | RegExp][] = [
		[`/accounts/${cash.id}`, 'PAYPAL*EXAMPLESTREAMINGCOMPANY'],
		['/finance-day', longName],
		['/suggestions', 'PAYPAL*EXAMPLESTREAMINGCOMPANY'],
		['/income', /EXAMPLEMANUFACTURINGCOMPANY/],
		['/bills', longName],
		[`/bills/${bill.id}`, longName]
	];
	for (const width of widths) {
		await page.setViewportSize({ width, height: 800 });
		for (const [path, text] of screens) {
			await page.goto(path);
			await expect(main.getByText(text).first()).toBeVisible();
			expect.soft(await past(page), `${path} at ${width}`).toBeLessThanOrEqual(0);
		}
	}
});

test("an open transaction's forms fit beside the sidebar", async ({ page }, info) => {
	await signInNew(page, info, 'Picker width');
	const { cash } = await household(page);
	const list = page.getByRole('region', { name: 'Transactions' });
	// Two bills of one name: what tells them apart shows in full on a narrow phone.
	// A day of two digits: "monthly on the 1st" would fit in the box.
	const today = await todayOf(page.request);
	const firstOn = today.slice(8) < '10' ? `${today.slice(0, 8)}10` : today;
	for (const repeat of ['monthly', 'yearly'])
		await add(page.request, '/bills', {
			name: 'County Water',
			expectedCents: 1234567,
			repeat,
			firstOn,
			paidFromAccountId: cash.id
		});
	await add(page.request, '/bills', {
		name: 'Gas',
		expectedCents: 8500,
		repeat: 'monthly',
		firstOn,
		paidFromAccountId: cash.id
	});
	for (const width of [320, 390, 768, 820]) {
		await page.setViewportSize({ width, height: 800 });
		await page.goto(`/accounts/${cash.id}`);
		const below = await openRow(list, 'PAYPAL*EXAMPLESTREAMINGCOMPANY');
		await below.getByRole('button', { name: 'Link', exact: true }).click();
		await expect(below.getByRole('group', { name: 'Link to' })).toBeVisible();
		await below.getByLabel('Bill', { exact: true }).selectOption({
			label: await below.getByRole('option', { name: /^County Water, monthly/ }).innerText()
		});
		await expect(below.getByLabel('Due date')).toBeVisible();
		// A line under a box says what the box cuts off, and nothing that it shows.
		await expect(below.getByText(/^Monthly on the/)).toBeVisible({ visible: width < 390 });
		await expect(below.getByText('Expected $12,345.67, not paid yet', { exact: true })).toBeVisible(
			{ visible: width < 820 }
		);
		await below.getByLabel('Bill', { exact: true }).selectOption({ label: 'Gas' });
		await expect(below.getByLabel('Due date')).toContainText('expected $85, not paid yet');
		await expect(below.getByText('Expected $85, not paid yet', { exact: true })).toBeVisible({
			visible: width < 390
		});
		expect.soft(await past(page), `the picker at ${width}`).toBeLessThanOrEqual(0);
	}
});

test('group settings hold long names', async ({ page }, info) => {
	const name = await signInNew(page, info, 'EXAMPLELONGFAMILYNAMEWITHOUTSPACE');
	const me = await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me'));
	const group = await add(page.request, '/groups', { name: name.slice(0, 60) });
	await add(page.request, `/groups/${group.id}/bill-types`, {
		name: 'HOMEOWNERSINSURANCEANDPROPERTYTAXES',
		portions: [{ personId: me.person.id, bp: 10000 }]
	});
	for (const width of widths) {
		await page.setViewportSize({ width, height: 800 });
		await page.goto(`/groups/${group.id}/settings`);
		await expect(page.getByText('HOMEOWNERSINSURANCEANDPROPERTYTAXES').first()).toBeVisible();
		expect.soft(await past(page), `at ${width}`).toBeLessThanOrEqual(0);
	}
});

test('popups have room for their content', async ({ page }, info) => {
	await signInNew(page, info, 'Popup width');
	const { today, bill } = await household(page);
	const savings = await addAccount(page.request, 'Rainy day', 'savings', 1234567, today);
	const main = page.getByRole('main');
	for (const width of [320, 390, 768]) {
		await page.setViewportSize({ width, height: 800 });

		await page.goto('/finance-day');
		await page.getByRole('button', { name: 'Balance at each finance day', exact: true }).click();
		const popup = page.locator('dialog[open]');
		await expect(popup.getByRole('button', { name: /^Details for/ }).first()).toBeVisible();
		await popupFits(page, `the look-ahead at ${width}`);
		for (const b of (await popup.getByRole('button', { name: /^Details for/ }).all()).slice(0, 2))
			await b.click();
		await expect(popup.getByRole('listitem').first()).toBeVisible();
		await popupFits(page, `an open day of the look-ahead at ${width}`);

		// A button near the left edge gives its form the room of a form.
		await page.goto(`/accounts/${savings.id}`);
		await main.getByRole('button', { name: 'Change', exact: true }).first().click();
		const rate = await popupFits(page, `the rate at ${width}`);
		expect
			.soft(rate.width, `the rate at ${width}`)
			.toBeGreaterThanOrEqual(Math.min(width - 32, 400));

		// A narrow phone has the date above Repeat, each in full.
		await page.goto(`/bills/${bill.id}`);
		await page.getByRole('button', { name: 'Bill menu' }).click();
		await popup.getByRole('button', { name: 'Edit', exact: true }).click();
		await popupFits(page, `Edit bill at ${width}`);
		const date = (await popup.getByLabel(/due date/i).boundingBox())!;
		const repeat = (await popup.getByLabel('Repeat').boundingBox())!;
		if (width < 390) expect.soft(repeat.y).toBeGreaterThanOrEqual(date.y + date.height);
		else expect.soft(repeat.x).toBeGreaterThanOrEqual(date.x + date.width);
		expect.soft(date.width, `the date at ${width}`).toBeGreaterThanOrEqual(140);
	}
});

test('amounts due and their menus fit a narrow phone', async ({ page }, info) => {
	await signInNew(page, info, 'Due narrow');
	const today = await todayOf(page.request);
	await ok(
		await page.request.put('/api/v1/me/finance-days', {
			headers: origin,
			data: { days: [Number(today.slice(8))] }
		})
	);
	const card = await addAccount(page.request, 'Everyday rewards card', 'card', -12345678, today);
	const loan = await addAccount(page.request, 'Summerhouse mortgage', 'loan', -42500000, today);
	const soon = new Date(`${today}T00:00:00Z`);
	soon.setUTCDate(soon.getUTCDate() + 5);
	const dueDay = soon.getUTCDate();
	for (const [id, details] of [
		[card.id, { dueDay, rateBp: 2499, minPaymentCents: 3500 }],
		[loan.id, { dueDay, rateBp: 650, paymentCents: 1234567, termMonths: 60 }]
	] as const) {
		const saved = await page.request.put(`/api/v1/accounts/${id}/details`, {
			headers: origin,
			data: details
		});
		expect(saved.ok(), await saved.text()).toBe(true);
	}
	// Every row at its widest: overdue, estimated and part paid, with an action.
	await page.context().route(/\/api\/v1\/accounts\/\d+\/due\b/, async (route) => {
		const response = await route.fetch();
		const json = (await response.json()) as object[];
		for (const d of json)
			Object.assign(d, {
				predicted: true,
				overdue: true,
				overdueSince: '2026-09-30',
				paidCents: 1234567
			});
		await route.fulfill({ response, json });
	});
	for (const width of [320, 390, 768]) {
		await page.setViewportSize({ width, height: 800 });
		for (const [id, name] of [
			[card.id, 'card'],
			[loan.id, 'loan']
		] as const) {
			await page.goto(`/accounts/${id}?tab=due`);
			const table = page.getByRole('main').getByRole('table');
			await expect(table).toBeVisible();
			const cut = await table.evaluate((t) => t.scrollWidth - t.parentElement!.clientWidth);
			expect.soft(cut, `the ${name}'s table at ${width}`).toBeLessThanOrEqual(0);
			expect.soft(await past(page), `the ${name}'s page at ${width}`).toBeLessThanOrEqual(0);
			// An amount in the key figures stays on one line, with its tag beside or below it.
			const figure = page.getByRole('list', { name: 'Key figures' }).getByRole('listitem').first();
			const amount = figure.getByText(/^\$[\d,.]+/).first();
			const lines = await amount.evaluate((e) => {
				const range = document.createRange();
				range.selectNodeContents([...e.childNodes].find((n) => n.textContent!.includes('$'))!);
				return range.getClientRects().length;
			});
			expect.soft(lines, `the ${name}'s amount owed at ${width}`).toBe(1);
			await table
				.getByRole('button', { name: /^Actions for/ })
				.first()
				.click();
			await popupFits(page, `the ${name}'s menu at ${width}`);
			if (name === 'loan') continue;
			await page.locator('dialog[open]').getByRole('button', { name: 'Plan a payment' }).click();
			await expect(page.getByLabel('Planned payment')).toBeVisible();
			expect.soft(await past(page), `the plan at ${width}`).toBeLessThanOrEqual(0);
		}
	}
});

test('a card that is overdue since months ago fits a narrow phone', async ({ page }, info) => {
	await signInNew(page, info, 'Late card narrow');
	const { today } = await household(page);
	const card = await addAccount(page.request, 'Everyday rewards card', 'card', -12345678, today);
	const soon = new Date(`${today}T00:00:00Z`);
	soon.setUTCDate(soon.getUTCDate() + 5);
	const saved = await page.request.put(`/api/v1/accounts/${card.id}/details`, {
		headers: origin,
		data: { dueDay: soon.getUTCDate(), rateBp: 2499, minPaymentCents: 3500 }
	});
	expect(saved.ok(), await saved.text()).toBe(true);
	// A new account has no past due dates, so the pages are given one that holds earlier ones.
	const late = { overdue: true, overdueSince: '2026-09-30', paidCents: 1234567, predicted: true };
	let given = 0;
	await page.context().route(/\/api\/v1\/(overview|finance-day)\b/, async (route) => {
		const response = await route.fetch();
		const json = await response.json();
		for (const d of json.due ?? []) given += Object.assign(d, late) ? 1 : 0;
		for (const p of json.panels ?? [])
			for (const item of p.toPay)
				if (item.due) {
					Object.assign(item, { overdue: true, predicted: true });
					given += Object.assign(item.due, late) ? 1 : 0;
				}
		await route.fulfill({ response, json });
	});
	for (const width of [320, 390, 768]) {
		await page.setViewportSize({ width, height: 800 });
		for (const path of ['/overview', '/finance-day']) {
			given = 0;
			await page.goto(path);
			await expect(page.getByText('Overdue since Sep 30, 2026').first()).toBeVisible();
			expect(given, path).toBeGreaterThan(0);
			expect.soft(await past(page), `${path} at ${width}`).toBeLessThanOrEqual(0);
		}
	}
});

test("the administrator's list and menus hold long names", async ({ page, browser }, info) => {
	const other = await browser.newContext();
	const name = await signInNew(await other.newPage(), info, 'EXAMPLELONGNAMEWITHOUTSPACESANYWHERE');
	await other.close();
	await signIn(page, 'Admin Avery', '/admin');
	// A time of the longest kind, whatever the time is now.
	await page.route(/\/api\/v1\/admin\/people\b/, async (route) => {
		const response = await route.fetch();
		const json = await response.json();
		for (const p of json) if (p.lastSignInAt) p.lastSignInAt = '2026-12-28T10:48:00Z';
		await route.fulfill({ response, json });
	});
	for (const width of [320, 390, 768]) {
		await page.setViewportSize({ width, height: 800 });
		await page.goto('/admin');
		const more = page.getByRole('button', { name: `Actions for ${name}`, exact: true });
		await expect(more).toBeVisible();
		const box = (await more.boundingBox())!;
		expect.soft(box.x + box.width, `the row at ${width}`).toBeLessThanOrEqual(width);
		expect.soft(await past(page), `the list at ${width}`).toBeLessThanOrEqual(0);
		for (const item of ['Relink', 'Remove access']) {
			await more.click();
			await popupFits(page, `the menu at ${width}`);
			await page.locator('dialog[open]').getByRole('button', { name: item, exact: true }).click();
			const ask = page.getByRole('dialog', {
				name: `${item === 'Relink' ? 'Relink' : 'Remove access for'} ${name}?`
			});
			await expect(ask).toBeVisible();
			const cut = await ask.evaluate((e) => e.scrollWidth - e.clientWidth);
			expect.soft(cut, `${item} at ${width}`).toBeLessThanOrEqual(0);
			await page.keyboard.press('Escape');
			await expect(ask).toBeHidden();
		}
	}
});
