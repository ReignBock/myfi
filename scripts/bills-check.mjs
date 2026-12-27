// Writes the money totals Jordan and Casey see on a running myFi server, so
// two runs of scripts/bills-check.sh can be compared with diff. The server
// must sign in with the fake provider.
//
// usage: node bills-check.mjs <server-url> <out.json>

import { writeFile } from 'node:fs/promises';

const [base, out] = process.argv.slice(2);
if (!out) throw new Error('usage: node bills-check.mjs <server-url> <out.json>');

/** Signs a made-up person in and returns a function that reads the API. */
async function signIn(sub) {
	const cookies = new Map();
	async function request(url) {
		const cookie = [...cookies].map(([name, value]) => `${name}=${value}`).join('; ');
		const res = await fetch(url, { redirect: 'manual', headers: { cookie } });
		for (const line of res.headers.getSetCookie()) {
			const pair = line.split(';')[0];
			const at = pair.indexOf('=');
			cookies.set(pair.slice(0, at), pair.slice(at + 1));
		}
		return res;
	}
	async function redirect(url) {
		const res = await request(url);
		const location = res.headers.get('location');
		if (!location) throw new Error(`signing in ${sub}: ${url} answered ${res.status}`);
		return new URL(location, url);
	}
	// The provider's page links each person to /authorize/pick.
	const pick = await redirect(`${base}/auth/login`);
	pick.pathname = '/authorize/pick';
	pick.searchParams.set('sub', sub);
	await request(await redirect(pick));

	return async (path) => {
		const res = await request(`${base}/api/v1${path}`);
		if (!res.ok) throw new Error(`GET ${path} answered ${res.status}: ${await res.text()}`);
		return res.json();
	};
}

async function groupMonths(get, groupId) {
	const months = [];
	for (const summary of await get(`/groups/${groupId}/months`)) {
		const view = await get(`/groups/${groupId}/months/${summary.month}`);
		months.push({
			month: summary.month,
			settled: summary.settled,
			balances: view.balances,
			transfers: view.transfers,
			billCount: summary.billCount
		});
	}
	return months;
}

/** The totals of one panel. Lists are left out: their items may gain fields. */
function panelTotals({ members, summary, toPay, lookAhead }) {
	return {
		members: members.map((m) => m.id),
		summary: {
			inCents: summary?.inCents,
			outCents: summary?.outCents,
			spendingCents: summary?.spendingCents,
			billsCents: summary?.billsCents
		},
		toPayTotal: (toPay ?? []).reduce((total, item) => total + (item.amountCents ?? 0), 0),
		toPayCount: toPay?.length ?? 0,
		afterBalance: lookAhead?.after?.balanceCents,
		lowest: { on: lookAhead?.lowest?.on, balance: lookAhead?.lowest?.balanceCents }
	};
}

async function totals(sub) {
	const get = await signIn(sub);
	const groups = {};
	for (const group of await get('/groups')) {
		groups[group.id] = await groupMonths(get, group.id);
		// Two empty results compare as equal, so an empty one is a failure.
		if (groups[group.id].length === 0) throw new Error(`${sub}: group ${group.id} has no months`);
	}
	if (Object.keys(groups).length === 0) throw new Error(`${sub} has no groups`);
	const panels = ((await get('/finance-day')).panels ?? []).map(panelTotals);
	if (panels.length === 0) throw new Error(`${sub} has no finance day panels`);
	return { today: (await get('/me')).today, groups, panels };
}

const sortKeys = (_, value) =>
	value && typeof value === 'object' && !Array.isArray(value)
		? Object.fromEntries(Object.entries(value).sort(([a], [b]) => a.localeCompare(b)))
		: value;

const result = { casey: await totals('casey'), jordan: await totals('jordan') };
await writeFile(out, `${JSON.stringify(result, sortKeys, '\t')}\n`);
