import type { APIRequestContext, Browser, BrowserContext, Page, TestInfo } from '@playwright/test';
import { appURL } from './constants';
import { expect } from './fixtures';
import { signIn, type TestUser } from './helpers';

// Every test makes its own group through the API, signed in as Jordan, with
// Casey as the second member. The four projects share one database and run in
// parallel, so group names carry the project and test names.

export type Seed = {
	groupId: number;
	jordanId: number;
	caseyId: number;
	billTypeId: number;
	today: string;
	casey: APIRequestContext;
	// name is the group's full name. A retry gets its own, so it never meets the
	// group an earlier attempt left behind.
	name: string;
};

// The second browser contexts seedGroup opened. closeSeeds closes them after
// each test.
const opened: BrowserContext[] = [];

// Unsafe requests with a session cookie need the Origin a browser would send.
export const origin = { Origin: appURL };

export async function ok<T>(res: Awaited<ReturnType<APIRequestContext['get']>>): Promise<T> {
	expect(res.ok(), `${res.url()} answered ${res.status()}: ${await res.text()}`).toBe(true);
	return (await res.json()) as T;
}

/** The month before "YYYY-MM-DD", as "YYYY-MM". */
export function monthBefore(date: string): string {
	const y = parseInt(date.slice(0, 4), 10);
	const m = parseInt(date.slice(5, 7), 10);
	return m === 1 ? `${y - 1}-12` : `${y}-${String(m - 1).padStart(2, '0')}`;
}

export function monthName(month: string): string {
	return new Date(`${month}-15T00:00:00Z`).toLocaleString('en-US', {
		month: 'long',
		timeZone: 'UTC'
	});
}

/**
 * Signs Jordan in on page and Casey in on a second browser context, then makes
 * a group of the two with one 50/50 bill type.
 */
export async function seedGroup(
	page: Page,
	browser: Browser,
	info: TestInfo,
	name: string
): Promise<Seed> {
	const full = `${name} ${info.project.name}${info.retry ? ` retry ${info.retry}` : ''}`;
	const caseyContext = await browser.newContext();
	opened.push(caseyContext);
	const caseyPage = await caseyContext.newPage();
	await signIn(caseyPage, 'Casey');
	const casey = caseyPage.request;
	const caseyMe = await ok<{ person: { id: number } }>(await casey.get('/api/v1/me'));

	await signIn(page, 'Jordan', '/profile');
	const jordan = page.request;
	const me = await ok<{ person: { id: number }; today: string }>(await jordan.get('/api/v1/me'));

	const group = await ok<{ id: number }>(
		await jordan.post('/api/v1/groups', {
			headers: origin,
			data: { name: full }
		})
	);
	await ok(
		await jordan.post(`/api/v1/groups/${group.id}/members`, {
			headers: origin,
			data: { personId: caseyMe.person.id }
		})
	);
	const billType = await ok<{ id: number }>(
		await jordan.post(`/api/v1/groups/${group.id}/bill-types`, {
			headers: origin,
			data: {
				name: 'Household',
				portions: [
					{ personId: me.person.id, bp: 5000 },
					{ personId: caseyMe.person.id, bp: 5000 }
				]
			}
		})
	);
	return {
		groupId: group.id,
		jordanId: me.person.id,
		caseyId: caseyMe.person.id,
		billTypeId: billType.id,
		today: me.today,
		casey,
		name: full
	};
}

/** A bill of the group that is paid once, already, on date. */
export async function addBill(
	request: APIRequestContext,
	s: Seed,
	name: string,
	payerId: number,
	cents: number,
	date: string,
	portions?: { personId: number; bp: number }[]
) {
	return ok<{ id: number }>(
		await request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name,
				expectedCents: cents,
				actualCents: cents,
				firstOn: date,
				repeat: 'never',
				split: { groupId: s.groupId, billTypeId: s.billTypeId, payerId, portions }
			}
		})
	);
}

/** A bill of the group that comes on the 1st of each month, from a month on. */
export async function addMonthlyBill(
	request: APIRequestContext,
	s: Pick<Seed, 'groupId' | 'billTypeId'>,
	name: string,
	payerId: number,
	expectedCents: number,
	startMonth: string
) {
	return ok<{ id: number }>(
		await request.post('/api/v1/bills', {
			headers: origin,
			data: {
				name,
				expectedCents,
				firstOn: `${startMonth}-01`,
				repeat: 'monthly',
				split: { groupId: s.groupId, billTypeId: s.billTypeId, payerId }
			}
		})
	);
}

/** Closes the contexts seedGroup opened. Run it in test.afterEach. */
export async function closeSeeds(): Promise<void> {
	await Promise.all(opened.splice(0).map((c) => c.close()));
}

/**
 * Signs user in on a new browser context, closed by closeSeeds, and returns its API client and
 * person ID.
 */
export async function signInOther(
	browser: Browser,
	user: TestUser
): Promise<{ request: APIRequestContext; id: number }> {
	const context = await browser.newContext();
	opened.push(context);
	const p = await context.newPage();
	await signIn(p, user);
	const me = await ok<{ person: { id: number } }>(await p.request.get('/api/v1/me'));
	return { request: p.request, id: me.person.id };
}

/** A group of the signed-in person alone, with one bill type unless types is false. */
export async function ownGroup(request: APIRequestContext, name: string, types = true) {
	const post = async (path: string, data: object) =>
		ok<{ id: number }>(await request.post(path, { headers: origin, data }));
	const me = await ok<{ person: { id: number } }>(await request.get('/api/v1/me'));
	const group = await post('/api/v1/groups', { name });
	if (types)
		await post(`/api/v1/groups/${group.id}/bill-types`, {
			name: 'Household',
			portions: [{ personId: me.person.id, bp: 10000 }]
		});
	return group;
}
