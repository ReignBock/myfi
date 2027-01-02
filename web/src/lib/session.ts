import { api, call } from './api/client.ts';
import type { components } from './api/schema';
import { applyDateSettings } from './dates.svelte.ts';
import { clearOfflineData } from './offline.ts';

export type Me = components['schemas']['Me'];

let meCache: Promise<Me> | null = null;

/**
 * The signed-in session's /me answer. The promise is cached for the page's
 * life, so every screen shares one request. A failed load is not cached.
 * The answer sets how every screen shows dates and times.
 */
export function loadMe(): Promise<Me> {
	if (!meCache) {
		const p = call<Me>(api.GET('/me'));
		meCache = p;
		p.then((me) => applyDateSettings(me.dates ?? {}, me.timeZone)).catch(() => {});
		p.catch(() => {
			if (meCache === p) meCache = null;
		});
	}
	return meCache;
}

// A new service worker starts without saved answers, and keeps those it saves only with
// the /me that says whose they are. Once it takes over an open page, /me is read again. The
// page keeps the answer it has until the new one is there. A page that has no /me, such as
// the landing page before sign-in, reads nothing. This read is not the person's, so an ended
// session does not open the sign-in page here, as call() does.
if (typeof navigator !== 'undefined' && 'serviceWorker' in navigator) {
	navigator.serviceWorker.addEventListener('controllerchange', async () => {
		const before = meCache;
		if (!before) return;
		try {
			const { data } = await api.GET('/me');
			if (!data || meCache !== before) return;
			meCache = Promise.resolve(data);
			applyDateSettings(data.dates ?? {}, data.timeZone);
		} catch {
			// The connection is lost: the page keeps the answer it has.
		}
	});
}

type Cleanup = () => Promise<void> | void;
const cleanups: Cleanup[] = [];

/** Registers work to run on sign-out, after the server ends the session. */
export function onSignOut(fn: Cleanup): void {
	cleanups.push(fn);
}

// The API answers saved for reading offline belong to this session.
onSignOut(clearOfflineData);

// The tab session keeps the last group shown and the time sign-in last
// started. Neither belongs to the next person who signs in on this tab.
onSignOut(() => {
	try {
		sessionStorage.removeItem('myfi.lastGroup');
		sessionStorage.removeItem('myfi.loginRedirectAt');
	} catch {
		// Storage is blocked or missing: nothing was kept.
	}
});

/**
 * Ends the session on the server, runs the registered cleanups, forgets the
 * cached /me, and loads the landing page afresh so no state in memory survives.
 * The offline data is deleted before the logout and again with the cleanups,
 * so an answer saved while the logout is in flight does not survive. When the server does not
 * end the session, it throws and changes nothing else. After that, a cleanup
 * that fails is logged and does not stop the rest.
 */
export async function signOut(): Promise<void> {
	try {
		await clearOfflineData();
	} catch (err) {
		console.warn('Deleting the offline data failed', err);
	}
	const res = await fetch('/auth/logout', { method: 'POST', credentials: 'same-origin' });
	if (!res.ok && res.status !== 401) {
		throw new Error(`Sign-out failed with status ${res.status}`);
	}
	for (const fn of cleanups) {
		try {
			await fn();
		} catch (err) {
			console.warn('A sign-out cleanup failed', err);
		}
	}
	meCache = null;
	location.assign('/');
}
