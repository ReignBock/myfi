// Addresses inside the app that more than one screen links to.

import { resolve } from '$app/paths';
import type { ResolvedPathname } from '$app/types';

/** What follows a path in an address: "?since=2026-12-04", or nothing. */
export type Query = '' | `?${string}`;

/** A bill, at one of its due dates and one of a card's payments when they are given. */
export function billHref(id: number, due?: string, payment?: number): ResolvedPathname {
	const query: Query = due ? `?due=${due}${payment ? `&payment=${payment}` : ''}` : '';
	return resolve(`/(app)/bills/[id]${query}`, { id: String(id) });
}

/** An account. */
export function accountHref(id: number, query: Query = ''): ResolvedPathname {
	return resolve(`/(app)/accounts/[id]${query}`, { id: String(id) });
}

/** A payment of a group in Splits. Without a month Splits finds it. */
export function entryHref(groupId: number, entryId: number, month?: string): ResolvedPathname {
	return resolve(
		`/(app)/splits?group=${groupId}${month ? `&month=${month}` : ''}&entry=${entryId}`
	);
}
