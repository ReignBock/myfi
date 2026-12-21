// How many transactions wait in the suggestions, for the sidebar's All
// Suggestions link. The sidebar reads it on desktop page changes, except on
// Overview and Suggestions: those pages read the suggestions themselves and
// set it, so it follows an Accept or a Reject at once.

import { backgroundApi, call } from './api/client.ts';
import { transactionCount } from './suggestions.ts';

let count = $state(0);
// Each read or set takes the next number; an answer is kept only if nothing
// newer came first.
let seq = 0;

/** The number waiting, 0 until read or when the read failed. */
export function waitingCount(): number {
	return count;
}

/** Sets the number waiting from a list of suggestions just read. */
export function setWaiting(list: { transactionId: number }[]): void {
	seq++;
	count = transactionCount(list);
}

/**
 * Reads the suggestions again, in the background: the answer never touches
 * the offline banner. A failure keeps the last number.
 */
export async function refreshWaiting(): Promise<void> {
	const mine = ++seq;
	try {
		const list = await call(backgroundApi.GET('/suggestions'));
		if (mine === seq) count = transactionCount(list);
	} catch {
		// The Suggestions screen shows its own errors.
	}
}

/**
 * Whether the shell reads the count itself on a page change: the sidebar
 * (desktop) and the Overview tab (phones) both show it. Not on the pages that
 * read the suggestions anyway.
 */
export function readsWaiting(path: string): boolean {
	return path !== '/overview' && path !== '/suggestions';
}
