// Bank connection: when Sync now may run, and what a sync did. The server
// enforces the limits; the page only shows them.

import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';

type SyncResult = components['schemas']['SyncResult'];
type Connection = components['schemas']['Connection'];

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

/**
 * A connection's state for the dot beside Sync now: ok within a day of the
 * last sync, stale after that or before the first, off when disconnected.
 * The text says how long ago: "Synced 12 min ago", or the date after a day.
 */
export function syncStatus(
	conn: Pick<Connection, 'status' | 'lastSyncedAt'>,
	now: Date
): { tone: 'ok' | 'stale' | 'off'; text: string } {
	if (conn.status === 'disconnected') return { tone: 'off', text: 'Bank disconnected' };
	if (!conn.lastSyncedAt) return { tone: 'stale', text: 'Not synced yet' };
	const mins = Math.floor((now.getTime() - Date.parse(conn.lastSyncedAt)) / 60000);
	if (mins < 1) return { tone: 'ok', text: 'Synced just now' };
	if (mins < 60) return { tone: 'ok', text: `Synced ${mins} min ago` };
	if (mins < 24 * 60) return { tone: 'ok', text: `Synced ${Math.floor(mins / 60)} h ago` };
	return { tone: 'stale', text: `Synced ${formatDate(conn.lastSyncedAt)}` };
}
