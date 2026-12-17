// Bank connection: when Sync now may run, and what a sync did. The server
// enforces the limits; the page only shows them.

import type { components } from './api/schema';

type SyncResult = components['schemas']['SyncResult'];

/** Milliseconds until next, or 0 when it has passed or cannot be read. */
export function msUntil(next: string | undefined, now: Date): number {
	if (!next) return 0;
	const t = Date.parse(next);
	if (Number.isNaN(t)) return 0;
	return Math.max(0, t - now.getTime());
}

/** Whether Sync now may run at now, given the connection's next allowed time. */
export function syncNowReady(next: string | undefined, now: Date): boolean {
	return msUntil(next, now) === 0;
}

/** What a sync did, as one sentence. */
export function syncResultText(r: Pick<SyncResult, 'added' | 'updated'>): string {
	const noun = r.added === 1 ? 'transaction' : 'transactions';
	return `Synced. ${r.added} new ${noun}, ${r.updated} updated.`;
}

/** How many Sync now runs are left, or nothing when unknown. */
export function syncLimitText(left: number | undefined): string {
	return left === undefined ? '' : `${left} of 10 left in 24 hours.`;
}
