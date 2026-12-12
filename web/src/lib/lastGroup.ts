// The group last shown on Splits, kept for the tab session. The tab bar's Add
// link opens that group's form.
import { writable } from 'svelte/store';

const key = 'myfi.lastGroup';

/** The last group shown on Splits, as stored, or null. */
export function loadLastGroup(): number | null {
	try {
		const id = parseInt(sessionStorage.getItem(key) ?? '', 10);
		return Number.isInteger(id) && id > 0 ? id : null;
	} catch {
		return null;
	}
}

/** The last group shown on Splits; the tab bar follows it. */
export const lastGroup = writable<number | null>(loadLastGroup());

/** Records the group Splits shows. */
export function saveLastGroup(id: number): void {
	lastGroup.set(id);
	try {
		sessionStorage.setItem(key, String(id));
	} catch {
		// Storage is blocked: the link still follows the store for this page.
	}
}
