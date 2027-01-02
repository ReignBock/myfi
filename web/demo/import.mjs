// Fills a fresh demo database through the running app, for `just demo`: a made-up
// household, Jordan and Casey. The argument is the database that the app uses.
// Every date is counted from today, so the data ends today whenever it is
// imported. bank.json is the demo bank; it keeps posting pay and payments on
// their days after the import.

import { execFileSync } from 'node:child_process';
import { chromium } from 'playwright';

const BASE = 'http://localhost:5173';
const BANK = 'http://localhost:9997';
const DATABASE = process.argv[2];
if (!DATABASE) throw new Error('usage: node demo/import.mjs <database>');

for (let i = 0; ; i++) {
	const up = await fetch(`${BASE}/api/v1/me`).then(
		(r) => r.status === 401,
		() => false
	);
	if (up) break;
	if (i === 120) throw new Error(`${BASE} did not start`);
	await new Promise((r) => setTimeout(r, 500));
}

const browser = await chromium.launch();

/** Signs a person in and returns their API calls. */
async function signIn(user) {
	const context = await browser.newContext({ baseURL: BASE, serviceWorkers: 'block' });
	const page = await context.newPage();
	await page.goto('/auth/login');
	await page.getByRole('link', { name: user, exact: true }).click();
	await page.waitForURL((u) => u.origin === BASE && !u.pathname.startsWith('/auth'));
	const call = (method) => async (path, data) => {
		const res = await page.request.fetch(`/api/v1${path}`, {
			method,
			headers: method === 'GET' ? {} : { Origin: BASE },
			data
		});
		const text = await res.text();
		if (!res.ok()) throw new Error(`${method} ${path} answered ${res.status()}: ${text}`);
		return text ? JSON.parse(text) : null;
	};
	return { get: call('GET'), post: call('POST'), put: call('PUT'), patch: call('PATCH') };
}

try {
	// Casey first, so Casey is there to share with.
	const casey = (await (await signIn('Casey')).get('/me')).person.id;
	const api = await signIn('Jordan');
	const { person, today } = await api.get('/me');
	await fill(api, person.id, casey, today);
	console.log(`Demo data imported, dated from ${today}. Open ${BASE} and sign in as Jordan.`);
} finally {
	await browser.close();
}

async function fill(api, jordan, casey, today) {
	const [year, month, dayNow] = today.split('-').map(Number);
	const iso = (d) => d.toISOString().slice(0, 10);
	/** The date n days from today; negative is before it. */
	const inDays = (n) => iso(new Date(Date.UTC(year, month - 1, dayNow + n)));
	/** A day, 1 to 28, of the month n months from this one. */
	const onDay = (n, day) => iso(new Date(Date.UTC(year, month - 1 + n, day)));
	/** The day of the month n days from today, one every month has. */
	const dueDay = (n) => Math.min(Number(inDays(n).slice(8)), 28);

	// ---------- The Household group ----------
	const group = (await api.post('/groups', { name: 'Household' })).id;
	await api.post(`/groups/${group}/members`, { personId: casey });
	const existing = await api.get(`/groups/${group}/bill-types`);
	const type = {};
	for (const [name, bp] of [
		['Rent', 5500],
		['Utilities', 5000],
		['Groceries', 5000],
		['Internet and phone', 5000],
		['Pet care', 3000],
		['Car', 5000]
	]) {
		const found = existing.find((t) => t.name === name);
		const portions = [
			{ personId: jordan, bp },
			{ personId: casey, bp: 10000 - bp }
		];
		type[name] = (found ?? (await api.post(`/groups/${group}/bill-types`, { name, portions }))).id;
	}

	// Monthly bills from three months ago on, with what each due date cost so far.
	const split = (name, payerId) => ({ groupId: group, billTypeId: type[name], payerId });
	const bills = {};
	for (const [name, bill, payerId, day, expectedCents, paid] of [
		['Rent', 'Maple Court Apartments', jordan, 1, 185000, [185000, 185000, 185000, 185000]],
		['Groceries', 'Green Basket Market', casey, 6, 15000, [14233, 16020, 13964, 15102]],
		['Utilities', 'City Electric', casey, 10, 13000, [13412, 11865, 12790, 14830]],
		['Internet and phone', 'Northwind Fiber', jordan, 12, 7999, [7999, 7999, 7999, 7999]],
		['Groceries', 'Hilltop Farm Stand', jordan, 19, 11000, [9871, 11248, 12510, 8735]],
		['Utilities', 'County Water', jordan, 20, 6000, [5840, 6112, 5577, 5903]]
	]) {
		const { id } = await api.post('/bills', {
			name: bill,
			expectedCents,
			firstOn: onDay(-3, day),
			repeat: 'monthly',
			split: split(name, payerId)
		});
		bills[bill] = id;
		for (let n = -3; n <= 0; n++) {
			const date = onDay(n, day);
			if (date <= today) await api.patch(`/bills/${id}/dues/${date}`, { actualCents: paid[n + 3] });
		}
	}
	// Two visits to the vet, each once.
	for (const [n, cents] of [
		[-3, 21500],
		[-1, 6489]
	])
		await api.post('/bills', {
			name: 'Riverside Vet Clinic',
			expectedCents: cents,
			actualCents: cents,
			firstOn: onDay(n, 15),
			repeat: 'never',
			split: split('Pet care', casey)
		});
	for (const n of [-3, -2]) {
		const path = `/groups/${group}/months/${onDay(n, 1).slice(0, 7)}`;
		await api.post(`${path}/settle`, { version: (await api.get(path)).version });
	}
	// The bank has this one's payment, 2 days ago: a suggestion to accept.
	const utilities = (
		await api.post('/bills', {
			name: 'City Utilities',
			expectedCents: 13840,
			firstOn: `${inDays(-2).slice(0, 7)}-${String(dueDay(-2)).padStart(2, '0')}`,
			repeat: 'monthly',
			split: split('Utilities', jordan)
		})
	).id;

	await api.put('/me/finance-days', { days: [1, 15] });

	// ---------- The bank ----------
	const setupToken = (await (await fetch(`${BANK}/setup-token`)).text()).trim();
	const bank = await api.post('/connections', { setupToken });
	await api.post(`/connections/${bank.id}/sync`);
	const synced = {};
	for (const a of await api.get('/accounts?view=mine')) synced[a.name] = a.id;
	const everyday = synced['Everyday Checking'];
	const shared = synced['Bills Checking'];
	const rainy = synced['Rainy Day Savings'];
	const card = synced['Rewards Card'];
	await api.patch(`/accounts/${everyday}`, { kind: 'checking', displayName: 'Everyday' });
	await api.patch(`/accounts/${shared}`, { kind: 'checking' });
	await api.patch(`/accounts/${rainy}`, { kind: 'savings' });
	await api.patch(`/accounts/${card}`, {
		kind: 'card',
		loginLink: 'https://example.com/login'
	});
	await api.put(`/accounts/${shared}/shares/${casey}`, { rights: 'edit' });

	// ---------- Manual accounts ----------
	const manual = async (name, kind, startingBalanceCents, startingOn, details) => {
		const { id } = await api.post('/accounts', { name, kind, startingBalanceCents, startingOn });
		if (details) await api.put(`/accounts/${id}/details`, details);
		return id;
	};
	const car = await manual('Car loan', 'loan', -1332800, onDay(-3, 20), {
		dueDay: 5,
		rateBp: 649,
		paymentCents: 43033,
		termMonths: 60,
		originalCents: 2200000,
		firstPaymentOn: onDay(-28, 5),
		paidFromAccountId: everyday
	});
	const appliance = await manual('Appliance store 0%', 'promotion', -160000, onDay(-3, 20), {
		dueDay: 8,
		rateBp: 0,
		paymentCents: 10000,
		promoEndOn: inDays(190),
		postPromoRateBp: 2999,
		purchaseOn: inDays(-190),
		purchaseCents: 210000,
		payoffDays: 45,
		paidFromAccountId: shared
	});
	const fund = await manual('Holiday Fund', 'savings', 60000, onDay(-3, 20));
	// Due in 3 days.
	await manual('Gas card', 'card', -48219, inDays(-20), {
		dueDay: dueDay(3),
		rateBp: 2799,
		minPaymentCents: 4000,
		paidFromAccountId: everyday
	});
	// Its payment was due 5 days ago: overdue.
	await manual('Student loan', 'loan', -1845000, inDays(-25), {
		dueDay: dueDay(-5),
		rateBp: 455,
		paymentCents: 18750,
		termMonths: 120,
		paidFromAccountId: everyday
	});

	await api.put(`/accounts/${card}/details`, {
		dueDay: dueDay(6),
		rateBp: 2499,
		minPaymentCents: 3500,
		paidFromAccountId: shared
	});
	const { id: sofa } = await api.post(`/accounts/${card}/promotions`, {
		name: 'Living room sofa',
		purchaseOn: inDays(-290),
		endOn: inDays(44),
		paymentCents: 7500,
		postPromoRateBp: 2699,
		balanceCents: 90000,
		purchaseCents: 180000,
		payoffDays: 30
	});

	await api.put(`/accounts/${rainy}/savings-rates/${onDay(-6, 1)}`, { rateBp: 425 });
	await api.put(`/accounts/${rainy}/savings-rates/${onDay(-1, 1)}`, { rateBp: 390 });
	await api.put(`/accounts/${fund}/savings-rates/${onDay(-3, 20)}`, { rateBp: 400 });
	for (let n = -2; n <= 0; n++) {
		if (onDay(n, 1) > today) continue;
		const { id } = await api.post(`/accounts/${fund}/entries`, {
			postedOn: onDay(n, 1),
			amountCents: 200 + 17 * (n + 2),
			description: 'Interest paid'
		});
		await api.put(`/transactions/${id}/interest`, { interest: true });
	}

	// ---------- The Savings deposit ----------
	// Rainy Day Savings pays off both promotions, not the Holiday Fund. It holds
	// the sofa. The deposit is too small for the appliance, whatever the day, and
	// the bank moves less than that on each finance day.
	await api.put(`/accounts/${rainy}/savings-deposit`, {
		amountCents: 5000,
		fromAccountId: everyday
	});
	await api.put(`/accounts/${appliance}/payoff-account`, { payoffAccountId: rainy });
	await api.put(`/accounts/${card}/payoff-account`, {
		promotionId: sofa,
		payoffAccountId: rainy
	});

	// ---------- Payments the bank has made ----------
	const rowsOf = async (id) => {
		const rows = [];
		let query = '';
		do {
			const page = await api.get(`/accounts/${id}/transactions${query}`);
			rows.push(...page.transactions);
			query = page.nextCursor ? `?cursor=${encodeURIComponent(page.nextCursor)}` : '';
		} while (query);
		return rows;
	};
	const saved = await rowsOf(rainy);
	const interest = saved.find((t) => t.description === 'INTEREST PAID');
	await api.put(`/accounts/${rainy}/interest-pick`, { transactionId: interest.id });
	for (const t of await rowsOf(everyday)) {
		if (t.description !== 'TRANSFER TO RAINY DAY SAVINGS') continue;
		const row = saved.find((r) => r.postedOn === t.postedOn && r.amountCents === -t.amountCents);
		await api.post(`/transactions/${t.id}/links`, { kind: 'transfer', inTransactionId: row.id });
	}
	const pay = async (from, description, targetAccountId) => {
		for (const t of await rowsOf(from)) {
			if (t.description !== description || t.postedOn <= onDay(-3, 20) || t.links.length > 0)
				continue;
			await api.post(`/transactions/${t.id}/links`, { kind: 'payment', targetAccountId });
		}
	};
	// Two months are settled, so only the due dates after them can take a link.
	// This month's internet payment stays unlinked: the finance day asks.
	for (const [description, bill, date] of [
		['MAPLE COURT APTS', 'Maple Court Apartments', onDay(-1, 1)],
		['MAPLE COURT APTS', 'Maple Court Apartments', onDay(0, 1)],
		['NORTHWIND FIBER', 'Northwind Fiber', onDay(-1, 12)]
	]) {
		const t = (await rowsOf(everyday)).find(
			(r) => r.description === description && r.postedOn === date
		);
		const billId = bills[bill];
		if (t)
			await api.post(`/transactions/${t.id}/links`, { kind: 'bill', billId, scheduledOn: date });
	}
	// Amounts due start on the day an account was added. The car loan's start with
	// its first payment here. Ten days leave the student loan's payment overdue.
	const added = (where, on) =>
		execFileSync('psql', [
			'-qd',
			DATABASE,
			'-c',
			`update accounts set created_at = ${on} ${where}`
		]);
	added(`where id <> ${car}`, "created_at - interval '10 days'");
	added(`where id = ${car}`, `date '${onDay(-3, 20)}'`);
	await pay(everyday, 'AUTO LOAN PMT', car);
	await pay(shared, 'APPLIANCE STORE PMT', appliance);
	// Casey shares the car loan's payment, from the first month that is not settled.
	const carBill = (await api.get('/bills')).find((b) => b.accountId === car).id;
	await api.put(`/bills/${carBill}/split`, { ...split('Car', jordan), fromOn: onDay(-1, 5) });
	for (const t of await rowsOf(everyday)) {
		if (t.description !== 'TRANSFER TO HOLIDAY FUND' || t.postedOn <= onDay(-3, 20)) continue;
		const row = await api.post(`/accounts/${fund}/entries`, {
			postedOn: t.postedOn,
			amountCents: -t.amountCents,
			description: 'Transfer from Everyday'
		});
		await api.post(`/transactions/${t.id}/links`, { kind: 'transfer', inTransactionId: row.id });
	}

	// ---------- Pay, budgets and bills paid from an account ----------
	// The bank has every Salary deposit up to today, so myFi links them. It posts
	// on the 5th and 20th, weekends included, so the pay keeps its date.
	await api.post(`/accounts/${everyday}/pay-sources`, {
		name: 'Salary',
		amountCents: 240000,
		schedule: 'semimonthly',
		day1: 5,
		day2: 20,
		startOn: onDay(-3, 5),
		closedDay: 'keep'
	});
	// Side work was due 2 days ago and has not arrived.
	await api.post(`/accounts/${everyday}/pay-sources`, {
		name: 'Side work',
		amountCents: 40000,
		schedule: 'monthly',
		day1: dueDay(-2),
		startOn: inDays(-2) < onDay(0, 1) ? onDay(-1, dueDay(-2)) : onDay(0, dueDay(-2)),
		closedDay: 'keep'
	});
	await api.put('/budgets', {
		members: [jordan],
		spendingAmountCents: 60000,
		defaultAccountId: everyday
	});
	await api.put('/budgets', {
		members: [jordan, casey].sort((a, b) => a - b),
		spendingAmountCents: 30000,
		defaultAccountId: shared
	});
	// The bank charged more than this 2 days ago: a match that asks.
	await api.post('/bills', {
		name: 'Car insurance',
		expectedCents: 120000,
		firstOn: inDays(-2),
		repeat: 'yearly',
		paidFromAccountId: shared
	});
	await api.post('/bills', {
		name: 'Phone bill',
		expectedCents: 6500,
		firstOn: inDays(4),
		repeat: 'monthly',
		paidFromAccountId: everyday
	});
	await api.put(`/bills/${utilities}/split/paid-from`, { paidFromAccountId: shared });
	await api.put(`/bills/${bills['Maple Court Apartments']}/split/paid-from`, {
		paidFromAccountId: everyday
	});

	const shop = (await rowsOf(everyday)).find((t) => t.description === 'CORNER BAKERY');
	await api.post(`/transactions/${shop.id}/comments`, { body: 'Birthday cake' });
}
