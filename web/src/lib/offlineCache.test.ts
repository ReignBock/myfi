import { describe, expect, it } from 'vitest';
import {
	answerApi,
	apiCache,
	dropOldRelease,
	routeOf,
	savedAtHeader,
	type Deps
} from './offlineCache';

const origin = 'https://myfi.example';
const at = new Date('2026-12-12T15:42:00Z');

/** A CacheStorage in memory, with what the rules use. */
function fakeCaches() {
	const stores = new Map<string, Map<string, Response>>();
	const open = async (name: string) => {
		let store = stores.get(name);
		if (!store) {
			store = new Map();
			stores.set(name, store);
		}
		const s = store;
		return {
			put: async (req: Request, res: Response) => void s.set(req.url, res),
			match: async (req: Request) => s.get(req.url)?.clone()
		} as unknown as Cache;
	};
	const caches = {
		open,
		keys: async () => [...stores.keys()],
		has: async (name: string) => stores.has(name),
		delete: async (name: string) => stores.delete(name),
		match: async (req: Request, opts?: { cacheName?: string }) =>
			stores
				.get(opts?.cacheName ?? '')
				?.get(req.url)
				?.clone()
	} as unknown as CacheStorage;
	return { caches, stores };
}

function get(path: string) {
	return new Request(`${origin}${path}`);
}

function json(body: unknown, status = 200) {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

const jordan = { kind: 'person', person: { id: 1, name: 'Jordan' }, timeZone: 'UTC' };
const casey = { kind: 'person', person: { id: 2, name: 'Casey' }, timeZone: 'UTC' };
const admin = { kind: 'admin', timeZone: 'UTC' };

function deps(caches: CacheStorage, answer: (r: Request) => Response | Promise<Response>): Deps {
	return { caches, fetch: async (r) => answer(r), now: () => at };
}

const offline = () => Promise.reject(new TypeError('Failed to fetch'));

describe('routeOf', () => {
	const shell = new Set(['/', '/_app/immutable/entry/start.js', '/icon.svg']);
	const route = (method: string, path: string, mode = 'cors') =>
		routeOf({ method, url: `${origin}${path}`, mode }, origin, shell);

	it('answers API reads', () => {
		expect(route('GET', '/api/v1/groups/3/months/2026-12')).toBe('api');
		expect(route('GET', '/api/v1/me')).toBe('api');
	});

	it('never touches writes, sign-in, the admin API, or other origins', () => {
		expect(route('POST', '/api/v1/groups')).toBe('pass');
		expect(route('PUT', '/api/v1/groups/3/bills/1')).toBe('pass');
		expect(route('GET', '/api/v1/admin/people')).toBe('pass');
		expect(route('GET', '/auth/logout')).toBe('pass');
		expect(
			routeOf({ method: 'GET', url: 'https://other.example/x.js', mode: 'cors' }, origin, shell)
		).toBe('pass');
	});

	it('marks the page loads that start a sign-in', () => {
		expect(route('GET', '/auth/login', 'navigate')).toBe('signIn');
		expect(route('GET', '/auth/login?return=%2Fsplits', 'navigate')).toBe('signIn');
		expect(route('GET', '/auth/callback?code=x&state=y', 'navigate')).toBe('signIn');
		expect(route('GET', '/auth/login', 'cors')).toBe('pass');
		expect(route('POST', '/auth/login', 'navigate')).toBe('pass');
	});

	it('answers page loads and the app shell files', () => {
		expect(route('GET', '/splits', 'navigate')).toBe('navigate');
		expect(route('GET', '/_app/immutable/entry/start.js')).toBe('shell');
		expect(route('GET', '/icon.svg', 'no-cors')).toBe('shell');
		expect(route('GET', '/unknown.js')).toBe('pass');
	});
});

describe('dropOldRelease', () => {
	it('deletes the files and the saved answers of the release before', async () => {
		const { caches, stores } = fakeCaches();
		await caches.open('myfi-shell-1');
		await caches.open('myfi-shell-2');
		await caches.open('another-app');
		await answerApi(
			get('/api/v1/overview'),
			deps(caches, () => json({ shape: 'old' }))
		);
		await dropOldRelease(caches, 'myfi-shell-2');
		expect([...stores.keys()]).toEqual(['myfi-shell-2', 'another-app']);

		const res = await answerApi(get('/api/v1/overview'), deps(caches, offline));
		expect(res.status).toBe(503);
	});

	it('leaves the answers that the new release saves', async () => {
		const { caches } = fakeCaches();
		await dropOldRelease(caches, 'myfi-shell-2');
		await answerApi(
			get('/api/v1/overview'),
			deps(caches, () => json({ shape: 'new' }))
		);
		const res = await answerApi(get('/api/v1/overview'), deps(caches, offline));
		expect(await res.json()).toEqual({ shape: 'new' });
	});
});

describe('answerApi', () => {
	it('saves a 2xx answer with its time and returns the network answer', async () => {
		const { caches } = fakeCaches();
		const res = await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ id: 3 }]))
		);
		expect(res.headers.get(savedAtHeader)).toBeNull();
		expect(await res.json()).toEqual([{ id: 3 }]);

		const saved = await caches.match(get('/api/v1/groups'), { cacheName: apiCache });
		expect(saved?.headers.get(savedAtHeader)).toBe(at.toISOString());
		expect(await saved?.json()).toEqual([{ id: 3 }]);
	});

	it('does not save an error answer', async () => {
		const { caches } = fakeCaches();
		const res = await answerApi(
			get('/api/v1/groups/9'),
			deps(caches, () => json({}, 404))
		);
		expect(res.status).toBe(404);
		expect(await caches.match(get('/api/v1/groups/9'), { cacheName: apiCache })).toBeUndefined();
	});

	it('returns the saved answer, marked with its time, without a connection', async () => {
		const { caches } = fakeCaches();
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ id: 3 }]))
		);
		const res = await answerApi(get('/api/v1/groups'), deps(caches, offline));
		expect(res.status).toBe(200);
		expect(res.headers.get(savedAtHeader)).toBe(at.toISOString());
		expect(await res.json()).toEqual([{ id: 3 }]);
	});

	it('returns a 503 problem without a connection when nothing was saved', async () => {
		const { caches } = fakeCaches();
		const res = await answerApi(get('/api/v1/groups'), deps(caches, offline));
		expect(res.status).toBe(503);
		expect(res.headers.get('Content-Type')).toBe('application/problem+json');
		expect(await res.json()).toMatchObject({ title: "You're offline.", status: 503 });
	});

	it('deletes the saved answers on a 401', async () => {
		const { caches, stores } = fakeCaches();
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ id: 3 }]))
		);
		const res = await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json({}, 401))
		);
		expect(res.status).toBe(401);
		expect(stores.has(apiCache)).toBe(false);
	});

	it('deletes the saved answers when /me names another person', async () => {
		const { caches, stores } = fakeCaches();
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(jordan))
		);
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ name: 'Jordan only' }]))
		);

		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(casey))
		);
		expect([...(stores.get(apiCache)?.keys() ?? [])]).toEqual([`${origin}/api/v1/me`]);
		const me = await caches.match(get('/api/v1/me'), { cacheName: apiCache });
		expect(await me?.json()).toEqual(casey);
	});

	it('keeps the saved answers when /me names the same person', async () => {
		const { caches, stores } = fakeCaches();
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(jordan))
		);
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([]))
		);
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(jordan))
		);
		expect(stores.get(apiCache)?.size).toBe(2);
	});

	it('deletes the saved answers and saves nothing for an administrator', async () => {
		const { caches, stores } = fakeCaches();
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(jordan))
		);
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([]))
		);
		const res = await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(admin))
		);
		expect(await res.json()).toEqual(admin);
		expect(stores.has(apiCache)).toBe(false);
	});

	it('deletes saved answers when /me arrives and no /me was saved', async () => {
		const { caches, stores } = fakeCaches();
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ name: 'Jordan only' }]))
		);
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(casey))
		);
		expect([...(stores.get(apiCache)?.keys() ?? [])]).toEqual([`${origin}/api/v1/me`]);
	});

	it('passes a network 500 through even with a saved copy', async () => {
		const { caches } = fakeCaches();
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ id: 3 }]))
		);
		const res = await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json({}, 500))
		);
		expect(res.status).toBe(500);
		expect(res.headers.get(savedAtHeader)).toBeNull();
	});

	for (const [name, header, value] of [
		['Cache-Control no-store', 'Cache-Control', 'no-store'],
		['Cache-Control private', 'Cache-Control', 'private, max-age=0'],
		['Set-Cookie', 'Set-Cookie', 'a=b']
	] as const) {
		it(`does not save an answer with ${name}`, async () => {
			const { caches } = fakeCaches();
			const answer = json([{ id: 3 }]);
			answer.headers.set(header, value);
			const res = await answerApi(
				get('/api/v1/groups'),
				deps(caches, () => answer)
			);
			expect(res.status).toBe(200);
			expect(await caches.match(get('/api/v1/groups'), { cacheName: apiCache })).toBeUndefined();
		});
	}

	it('still checks the owner when /me is marked no-store', async () => {
		const { caches, stores } = fakeCaches();
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => json(jordan))
		);
		await answerApi(
			get('/api/v1/groups'),
			deps(caches, () => json([{ name: 'Jordan only' }]))
		);
		const me = json(casey);
		me.headers.set('Cache-Control', 'no-store');
		await answerApi(
			get('/api/v1/me'),
			deps(caches, () => me)
		);
		expect(stores.has(apiCache)).toBe(false);
	});
});
