// The service worker's rules for API answers, kept here so Vitest can test
// them. src/service-worker/index.ts wires them to the worker's events.

/** The cache that holds the last API answers, for reading without a connection. */
export const apiCache = 'myfi-api';

/** The header on an answer read from apiCache: when it was saved, as an ISO time. */
export const savedAtHeader = 'X-Myfi-Saved-At';

const apiPrefix = '/api/v1/';
const mePath = '/api/v1/me';

/** What the service worker does with a request. */
export type Route = 'api' | 'navigate' | 'shell' | 'pass';

/**
 * Picks how to answer a request. Only GET requests to this origin are
 * answered by the worker. Sign-in and the admin API always go to the network
 * untouched, and nothing from them is saved.
 */
export function routeOf(
	request: { method: string; url: string; mode: string },
	origin: string,
	shell: Set<string>
): Route {
	if (request.method !== 'GET') return 'pass';
	const url = new URL(request.url);
	if (url.origin !== origin) return 'pass';
	const path = url.pathname;
	if (path === '/auth' || path.startsWith('/auth/')) return 'pass';
	if (path.startsWith(apiPrefix)) {
		return path.startsWith(`${apiPrefix}admin/`) || path === `${apiPrefix}admin` ? 'pass' : 'api';
	}
	if (request.mode === 'navigate') return 'navigate';
	if (shell.has(path)) return 'shell';
	return 'pass';
}

export interface Deps {
	caches: CacheStorage;
	fetch: (request: Request) => Promise<Response>;
	now: () => Date;
}

/** The answer when there is no connection and nothing was saved. */
export function offlineProblem(): Response {
	return new Response(
		JSON.stringify({ type: 'about:blank', title: "You're offline.", status: 503 }),
		{
			status: 503,
			headers: { 'Content-Type': 'application/problem+json' }
		}
	);
}

type MeBody = { kind?: string; person?: { id?: number } };

async function personId(res: Response | undefined): Promise<number | null> {
	if (!res) return null;
	try {
		const me = (await res.json()) as MeBody;
		return me.kind === 'person' && typeof me.person?.id === 'number' ? me.person.id : null;
	} catch {
		return null;
	}
}

/**
 * Answers a GET to the API, network first.
 *
 * A 2xx answer is saved in apiCache with the time. A 401 deletes apiCache: the
 * session ended, so its data is not kept. Without a connection it returns the
 * saved answer, marked with savedAtHeader, or a 503 problem.
 *
 * The saved /me names the person whose data apiCache holds. When /me now
 * names someone else, or an administrator, apiCache is deleted before the
 * answer reaches the page, so one person never reads another's saved data.
 */
export async function answerApi(request: Request, deps: Deps): Promise<Response> {
	let res: Response;
	try {
		res = await deps.fetch(request);
	} catch {
		const saved = await deps.caches.match(request, { cacheName: apiCache });
		return saved ?? offlineProblem();
	}
	if (res.status === 401) {
		await deps.caches.delete(apiCache);
		return res;
	}
	if (!res.ok) return res;

	if (new URL(request.url).pathname === mePath) {
		const now = await personId(res.clone());
		if (now === null) {
			// An administrator, or an answer that names nobody: keep nothing.
			await deps.caches.delete(apiCache);
			return res;
		}
		const before = await personId(await deps.caches.match(request, { cacheName: apiCache }));
		if (before !== null && before !== now) await deps.caches.delete(apiCache);
	}

	const headers = new Headers(res.headers);
	headers.set(savedAtHeader, deps.now().toISOString());
	const copy = new Response(await res.clone().arrayBuffer(), {
		status: res.status,
		statusText: res.statusText,
		headers
	});
	const cache = await deps.caches.open(apiCache);
	await cache.put(request, copy);
	return res;
}
