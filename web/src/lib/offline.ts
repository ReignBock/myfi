import { readable, writable } from 'svelte/store';
import { apiCache, savedAtHeader } from './offlineCache.ts';

/**
 * Whether the device has a connection, from navigator.onLine and the online
 * and offline events. Buttons that change data read it.
 */
export const online = readable(
	typeof navigator === 'undefined' || navigator.onLine !== false,
	(set) => {
		if (typeof navigator !== 'undefined') set(navigator.onLine !== false);
		if (typeof addEventListener !== 'function') return;
		const up = () => set(true);
		const down = () => set(false);
		addEventListener('online', up);
		addEventListener('offline', down);
		return () => {
			removeEventListener('online', up);
			removeEventListener('offline', down);
		};
	}
);

/**
 * When the oldest saved answer on screen was saved, or null while the pages
 * show live data. The API client sets it from every answer.
 */
export const savedAt = writable<Date | null>(null);

/**
 * Notes one API answer. An answer from the device's saved copy sets savedAt,
 * keeping the oldest time. A live 2xx answer clears it. Other answers, such as
 * the offline 503, change nothing.
 */
export function noteAnswer(res: Response): void {
	const header = res.headers.get(savedAtHeader);
	if (header) {
		const t = new Date(header);
		if (Number.isNaN(t.getTime())) return;
		savedAt.update((old) => (old && old <= t ? old : t));
	} else if (res.ok) {
		savedAt.set(null);
	}
}

/**
 * A saved time as the install time zone's clock shows it, like "3:42 PM".
 * Without a time zone it uses the device's.
 */
export function formatSavedTime(t: Date, timeZone?: string): string {
	return new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', timeZone })
		.format(t)
		.replace(/\s/g, ' ');
}

/** Deletes the API answers saved on this device. Sign-out runs it. */
export async function clearOfflineData(): Promise<void> {
	savedAt.set(null);
	if (typeof caches === 'undefined') return;
	await caches.delete(apiCache);
}
