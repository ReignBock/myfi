// The service worker's rules for API answers, kept here so Vitest can test
// them. src/service-worker/index.ts wires them to the worker's events.

/** The cache that holds the last API answers, for reading without a connection. */
export const apiCache = 'myfi-api';

/** The header on an answer read from apiCache: when it was saved, as an ISO time. */
export const savedAtHeader = 'X-Myfi-Saved-At';

/** The start of the name of each release's shell cache. */
export const shellCachePrefix = 'myfi-shell-';

const apiPrefix = '/api/v1/';
const mePath = '/api/v1/me';

/** What the service worker does with a request. */
type Route = 'api' | 'navigate' | 'shell' | 'signIn' | 'pass';

// Page loads that start a session. Saved answers are deleted first, so every
// sign-in starts with an empty apiCache.
const signInPaths = new Set(['/auth/login', '/auth/callback']);

/**
 * Picks how to answer a request. Only GET requests to this origin are
 * answered by the worker. Nothing from sign-in or the admin API is saved, and
 * both go to the network unchanged. A page load of the sign-in or its
 * callback is 'signIn': the worker deletes apiCache before passing it on.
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
	if (path === '/auth' || path.startsWith('/auth/')) {
		return request.mode === 'navigate' && signInPaths.has(path) ? 'signIn' : 'pass';
	}
	if (path.startsWith(apiPrefix)) {
		return path.startsWith(`${apiPrefix}admin/`) || path === `${apiPrefix}admin` ? 'pass' : 'api';
	}
	if (request.mode === 'navigate') return 'navigate';
	if (shell.has(path)) return 'shell';
	return 'pass';
}

/**
 * Deletes what the release before saved, when a new one takes over: its files, and the
 * API answers, which can have another shape than the new pages read.
 */
export async function dropOldRelease(caches: CacheStorage, shellCache: string): Promise<void> {
	const old = (await caches.keys()).filter(
		(name) => name === apiCache || (name.startsWith(shellCachePrefix) && name !== shellCache)
	);
	await Promise.all(old.map((name) => caches.delete(name)));
}

export interface Deps {
	caches: CacheStorage;
	fetch: (request: Request) => Promise<Response>;
	now: () => Date;
}

/** The answer when there is no connection and nothing was saved. */
function offlineProblem(): Response {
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
 * Saved answers with no saved /me are deleted too.
 *
 * Answers marked no-store or private, or that set a cookie, are never saved.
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
		// Unless the saved /me names this same person, what is saved may be
		// someone else's: delete it.
		if (before !== now) await deps.caches.delete(apiCache);
	}

	// The guard above runs first, so a /me that is not saved still checks the owner.
	// The Go API sends no Cache-Control on purpose (internal/api/server.go,
	// NewHandler). If it ever marks answers private, this check stops all
	// offline reading.
	const cacheControl = res.headers.get('Cache-Control')?.toLowerCase() ?? '';
	if (/\b(no-store|private)\b/.test(cacheControl) || res.headers.has('Set-Cookie')) return res;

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
