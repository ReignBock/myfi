// The service worker makes the installed app open without a connection and
// show the last API answers it loaded. The rules for API answers live in
// #lib/offlineCache.ts; this file wires them to the worker's events.
import { version } from '$app/env';
import { assets, immutable } from '$app/manifest';
import { self } from '$app/service-worker';
import { answerApi, apiCache, routeOf } from '#lib/offlineCache.ts';

// Each release gets its own shell cache, so a new release replaces the old files.
const shellCache = `myfi-shell-${version}`;

// index.html answers every app route, so it is saved under "/".
const shellFiles = [
	'/',
	...immutable.map((f) => `/${f.path}`),
	...assets.map((f) => `/${f.path}`).filter((p) => p !== '/service-worker.js')
];
const shell = new Set(shellFiles);

self.addEventListener('install', (event) => {
	event.waitUntil(
		caches
			.open(shellCache)
			.then((cache) => cache.addAll(shellFiles))
			// Trade-off: a new release takes over at once, so an open tab of the old one
			// can miss an old file it had not loaded yet, until it reloads.
			.then(() => self.skipWaiting())
	);
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		caches
			.keys()
			.then((names) =>
				Promise.all(
					names
						.filter((n) => n.startsWith('myfi-shell-') && n !== shellCache)
						.map((n) => caches.delete(n))
				)
			)
			.then(() => self.clients.claim())
	);
});

/** Network first; without a connection, the saved index.html. */
async function answerNavigation(request: Request): Promise<Response> {
	try {
		return await fetch(request);
	} catch (err) {
		const saved = await caches.match('/', { cacheName: shellCache });
		if (saved) return saved;
		throw err;
	}
}

/** The release's own files never change, so the saved copy answers first. */
async function answerShell(request: Request): Promise<Response> {
	const saved = await caches.match(request, { cacheName: shellCache });
	return saved ?? fetch(request);
}

self.addEventListener('fetch', (event) => {
	const { request } = event;
	switch (routeOf(request, self.location.origin, shell)) {
		case 'api':
			event.respondWith(
				answerApi(request, { caches, fetch: (r) => fetch(r), now: () => new Date() })
			);
			return;
		case 'navigate':
			event.respondWith(answerNavigation(request));
			return;
		case 'shell':
			event.respondWith(answerShell(request));
			return;
		case 'signIn':
			// Every sign-in starts with nothing saved, so a new session can never
			// read the answers of one that ended without signing out.
			event.respondWith(caches.delete(apiCache).then(() => fetch(request)));
			return;
		case 'pass':
			return;
	}
});
