// How many transactions wait in the suggestions, for the sidebar's All
// Suggestions link. The sidebar reads it again on each page change; the
// Overview and the Suggestions screen set it from what they read, so it
// follows an Accept or a Reject at once.

import { api, call } from './api/client.ts';
import { transactionCount } from './suggestions.ts';

let count = $state(0);

/** The number waiting, 0 until read or when the read failed. */
export function waitingCount(): number {
	return count;
}

/** Sets the number waiting from a list of suggestions just read. */
export function setWaiting(list: { transactionId: number }[]): void {
	count = transactionCount(list);
}

/** Reads the suggestions again. A failure keeps the last number. */
export async function refreshWaiting(): Promise<void> {
	try {
		setWaiting(await call(api.GET('/suggestions')));
	} catch {
		// The Suggestions screen shows its own errors.
	}
}
