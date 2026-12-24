import { describe, expect, it } from 'vitest';
import { msUntil, syncLimitText, syncNowReady, syncResultText, syncStatus } from './bankConnection';

const now = new Date('2026-12-14T15:00:00Z');

describe('syncNowReady', () => {
	it('is ready with no next time', () => {
		expect(syncNowReady(undefined, now)).toBe(true);
	});
	it('is ready at or after the next time', () => {
		expect(syncNowReady('2026-12-14T15:00:00Z', now)).toBe(true);
		expect(syncNowReady('2026-12-14T14:59:00Z', now)).toBe(true);
	});
	it('waits before the next time', () => {
		expect(syncNowReady('2026-12-14T15:15:00Z', now)).toBe(false);
	});
	it('is ready when the time cannot be read', () => {
		expect(syncNowReady('soon', now)).toBe(true);
	});
});

describe('msUntil', () => {
	it('counts down to the next time', () => {
		expect(msUntil('2026-12-14T15:15:00Z', now)).toBe(15 * 60 * 1000);
	});
	it('is zero once the time has passed or cannot be read', () => {
		expect(msUntil('2026-12-14T14:00:00Z', now)).toBe(0);
		expect(msUntil(undefined, now)).toBe(0);
		expect(msUntil('soon', now)).toBe(0);
	});
});

describe('syncResultText', () => {
	it('counts new and updated transactions', () => {
		expect(syncResultText({ added: 3, updated: 2 })).toBe('Synced. 3 new transactions, 2 updated.');
	});
	it('says one transaction', () => {
		expect(syncResultText({ added: 1, updated: 0 })).toBe('Synced. 1 new transaction, 0 updated.');
	});
	it('says none', () => {
		expect(syncResultText({ added: 0, updated: 0 })).toBe('Synced. 0 new transactions, 0 updated.');
	});
});

describe('syncLimitText', () => {
	it('gives the runs left', () => {
		expect(syncLimitText(9)).toBe('9 of 10 left in 24 hours.');
		expect(syncLimitText(0)).toBe('0 of 10 left in 24 hours.');
	});

	it('is empty when the count is unknown', () => {
		expect(syncLimitText(undefined)).toBe('');
	});
});

describe('syncStatus', () => {
	const at = (iso: string) => ({ status: 'connected' as const, lastSyncedAt: iso });
	it('reads how long ago the last sync ran', () => {
		expect(syncStatus(at('2026-12-14T14:59:30Z'), now)).toEqual({
			tone: 'ok',
			text: 'Synced just now'
		});
		expect(syncStatus(at('2026-12-14T14:48:00Z'), now)).toEqual({
			tone: 'ok',
			text: 'Synced 12 min ago'
		});
		expect(syncStatus(at('2026-12-14T10:00:00Z'), now)).toEqual({
			tone: 'ok',
			text: 'Synced 5 h ago'
		});
	});
	it('is stale after a day, with the date', () => {
		expect(syncStatus(at('2026-12-13T14:00:00Z'), now)).toEqual({
			tone: 'stale',
			text: 'Synced Dec 13, 2026'
		});
	});
	it('says when it has not synced or is disconnected', () => {
		expect(syncStatus({ status: 'connected' }, now)).toEqual({
			tone: 'stale',
			text: 'Not synced yet'
		});
		expect(
			syncStatus({ status: 'disconnected', lastSyncedAt: '2026-12-14T14:59:30Z' }, now)
		).toEqual({
			tone: 'off',
			text: 'Bank disconnected'
		});
	});
});
