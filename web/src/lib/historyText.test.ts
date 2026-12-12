import { describe, expect, it } from 'vitest';
import {
	billLink,
	formatDay,
	formatDayTime,
	historyText,
	latestBillMonths,
	type HistoryEntry
} from './historyText';

const jordan = { id: 1, name: 'Jordan' };
const casey = { id: 2, name: 'Casey' };
const names = new Map([
	[1, 'Jordan'],
	[2, 'Casey'],
	[3, 'Riley']
]);
const types = new Map([
	[10, 'Utilities'],
	[11, 'Household']
]);

const electric = {
	id: 7,
	billTypeId: 10,
	payee: 'Electric',
	payerId: 1,
	date: '2026-11-05',
	month: '2026-11',
	expectedCents: null,
	actualCents: 18000,
	comment: '',
	recurringBillId: null,
	portions: [
		{ personId: 1, bp: 5000 },
		{ personId: 2, bp: 5000 }
	]
};

function entry(over: Partial<HistoryEntry>): HistoryEntry {
	return {
		id: 1,
		at: '2026-12-12T14:05:00Z',
		actor: casey,
		kind: 'bill.created',
		billId: 7,
		month: '2026-11',
		before: null,
		after: null,
		...over
	};
}

function updated(after: Record<string, unknown>, before: Record<string, unknown> = electric) {
	return historyText(
		entry({ kind: 'bill.updated', before, after: { ...before, ...after } }),
		names,
		types
	);
}

describe('historyText', () => {
	it('bill.created names the actor and the payee', () => {
		const t = historyText(entry({ kind: 'bill.created', after: electric }), names, types);
		expect(t.title).toBe('Casey added Electric');
		expect(t.changes).toEqual(['Amount $180', 'Paid by Jordan', 'Split Jordan 50%, Casey 50%']);
	});

	it('bill.created by the recurring bill generator reads Recurring bill', () => {
		const mortgage = { ...electric, payee: 'Mortgage', actualCents: null, expectedCents: 500000 };
		const t = historyText(
			entry({ kind: 'bill.created', actor: null, after: mortgage }),
			names,
			types
		);
		expect(t.title).toBe('Recurring bill added Mortgage');
		expect(t.changes).toEqual(['Expected $5,000', 'Paid by Jordan', 'Split Jordan 50%, Casey 50%']);
	});

	it('bill.deleted reads the record before the change', () => {
		const t = historyText(entry({ kind: 'bill.deleted', before: electric }), names, types);
		expect(t.title).toBe('Casey deleted Electric');
		expect(t.changes).toEqual(['Amount $180', 'Paid by Jordan', 'Split Jordan 50%, Casey 50%']);
	});

	it('bill.updated lists each changed field', () => {
		const t = updated({
			actualCents: 21200,
			expectedCents: 18000,
			payee: 'Power Co',
			billTypeId: 11,
			payerId: 2,
			date: '2026-11-07',
			comment: 'Rate went up',
			portions: [
				{ personId: 1, bp: 6000 },
				{ personId: 2, bp: 4000 }
			]
		});
		expect(t.title).toBe('Casey changed Power Co');
		expect(t.changes).toEqual([
			'Amount $180 to $212',
			'Expected amount set to $180',
			'Payee Electric to Power Co',
			'Type Utilities to Household',
			'Paid by Jordan to Casey',
			'Date 5 November 2026 to 7 November 2026',
			'Comment set to "Rate went up"',
			'Split Jordan 50%, Casey 50% to Jordan 60%, Casey 40%'
		]);
	});

	it('bill.updated with one change lists only that change', () => {
		expect(updated({ actualCents: 21200 })).toEqual({
			title: 'Casey changed Electric',
			changes: ['Amount $180 to $212']
		});
	});

	it('bill.updated says when a value is removed', () => {
		const t = updated({ actualCents: null, comment: '' }, { ...electric, comment: 'Late' });
		expect(t.changes).toEqual(['Amount $180 removed', 'Comment "Late" removed']);
	});

	it('bill.updated names the month a bill moved to', () => {
		const t = updated({ date: '2026-12-01', month: '2026-12' });
		expect(t.changes).toEqual([
			'Date 5 November 2026 to 1 December 2026',
			'Month November 2026 to December 2026'
		]);
	});

	it('bill.updated keeps the order of portions out of the comparison', () => {
		const t = updated({
			portions: [
				{ personId: 2, bp: 5000 },
				{ personId: 1, bp: 5000 }
			]
		});
		expect(t.changes).toEqual([]);
	});

	it('bill.updated says a type changed when a type name is unknown', () => {
		expect(updated({ billTypeId: 99 }).changes).toEqual(['Type changed']);
		const noTypes = historyText(
			entry({ kind: 'bill.updated', before: electric, after: { ...electric, billTypeId: 11 } }),
			names
		);
		expect(noTypes.changes).toEqual(['Type changed']);
	});

	it('a person with no name reads Someone', () => {
		const t = updated({ payerId: 42 });
		expect(t.changes).toEqual(['Paid by Jordan to Someone']);
		const actor = historyText(
			entry({ actor: { id: 42, name: '' }, kind: 'bill.created', after: electric }),
			new Map(),
			types
		);
		expect(actor.title).toBe('Someone added Electric');
		expect(actor.changes).toContain('Split Someone 50%, Someone 50%');
	});

	it('the names map wins over the actor record', () => {
		const t = historyText(
			entry({ actor: { id: 1, name: 'Old name' }, kind: 'bill.created', after: electric }),
			names,
			types
		);
		expect(t.title).toBe('Jordan added Electric');
	});

	it('keeps every digit of an amount above 2^31 cents', () => {
		const t = updated({ actualCents: 99_999_999_999 });
		expect(t.changes).toEqual(['Amount $180 to $999,999,999.99']);
		const big = updated(
			{ actualCents: 2_147_483_649 },
			{ ...electric, actualCents: 2_147_483_648 }
		);
		expect(big.changes).toEqual(['Amount $21,474,836.48 to $21,474,836.49']);
	});

	it('an unknown field reads as other details', () => {
		expect(updated({ color: 'blue' }).changes).toEqual(['Other details changed']);
	});

	it('a field that does not change is not listed', () => {
		expect(updated({ id: 7, recurringBillId: null }).changes).toEqual([]);
	});

	it('month.settled lists the recorded transfers', () => {
		const t = historyText(
			entry({
				kind: 'month.settled',
				actor: jordan,
				billId: null,
				after: {
					settledAt: '2026-12-12T14:05:00Z',
					settledBy: 1,
					transfers: [{ fromPersonId: 1, toPersonId: 2, cents: 239400 }]
				}
			}),
			names
		);
		expect(t).toEqual({
			title: 'Jordan settled November 2026',
			changes: ['Jordan paid Casey $2,394']
		});
	});

	it('month.settled with no transfers says nobody owed anything', () => {
		const t = historyText(
			entry({
				kind: 'month.settled',
				actor: jordan,
				billId: null,
				after: { settledAt: '2026-12-12T14:05:00Z', settledBy: 1, transfers: [] }
			}),
			names
		);
		expect(t.changes).toEqual(['Nobody owed anything.']);
	});

	it('month.reopened names the month', () => {
		const t = historyText(
			entry({ kind: 'month.reopened', actor: jordan, billId: null, before: {} }),
			names
		);
		expect(t).toEqual({ title: 'Jordan reopened November 2026', changes: [] });
	});

	it('an unknown kind gives a generic title', () => {
		const t = historyText(
			entry({ kind: 'bill.archived' as HistoryEntry['kind'], after: electric }),
			names
		);
		expect(t).toEqual({ title: 'Casey made a change', changes: [] });
	});

	it('a bill record that is missing or malformed gives a generic title', () => {
		expect(historyText(entry({ kind: 'bill.created', after: null }), names)).toEqual({
			title: 'Casey made a change',
			changes: []
		});
		const odd = historyText(
			entry({
				kind: 'bill.updated',
				before: { payee: 5, portions: 'none', actualCents: 'x' },
				after: { payee: 6, portions: [null], actualCents: 1.5 }
			}),
			names
		);
		expect(odd.title).toBe('Casey made a change');
	});

	it('a month change with no month names a month', () => {
		const t = historyText(
			entry({ kind: 'month.reopened', actor: null, billId: null, month: null }),
			names
		);
		expect(t.title).toBe('Recurring bill reopened a month');
	});
});

describe('billLink', () => {
	it('links a bill change to the month it belongs to', () => {
		const e = entry({ kind: 'bill.updated', before: electric, after: electric });
		expect(billLink(e, new Set())).toEqual({ billId: 7, month: '2026-11' });
	});
	it('uses the month the bill moved to', () => {
		const e = entry({
			kind: 'bill.updated',
			before: electric,
			after: { ...electric, month: '2026-12' }
		});
		expect(billLink(e, new Set())?.month).toBe('2026-12');
	});
	it('links a bill in a settled month, whose page shows it read-only', () => {
		const e = entry({ kind: 'bill.created', after: electric });
		expect(billLink(e, new Set())).toEqual({ billId: 7, month: '2026-11' });
	});
	it('does not link a deleted bill or a month change', () => {
		expect(billLink(entry({ kind: 'bill.deleted', before: electric }), new Set())).toBe(null);
		expect(billLink(entry({ kind: 'bill.created', after: electric }), new Set([7]))).toBe(null);
		expect(billLink(entry({ kind: 'month.settled', billId: null }), new Set())).toBe(null);
	});
	it('links every entry of a bill to the newest month seen for it', () => {
		// Newest first: settling moved the bill from November to December.
		const moved = entry({
			id: 3,
			kind: 'bill.updated',
			before: electric,
			after: { ...electric, month: '2026-12' }
		});
		const edited = entry({ id: 2, kind: 'bill.updated', before: electric, after: electric });
		const created = entry({ id: 1, kind: 'bill.created', after: electric });
		const other = entry({ id: 4, kind: 'bill.created', billId: 8, after: { ...electric, id: 8 } });
		const latest = latestBillMonths([other, moved, edited, created]);
		expect(billLink(edited, new Set(), latest)?.month).toBe('2026-12');
		expect(billLink(created, new Set(), latest)?.month).toBe('2026-12');
		expect(billLink(other, new Set(), latest)?.month).toBe('2026-11');
	});
	it('does not link an entry whose kind is not a string', () => {
		const e = entry({ kind: null as unknown as HistoryEntry['kind'], after: electric });
		expect(billLink(e, new Set())).toBe(null);
		expect(historyText(e, names).title).toBe('Casey made a change');
	});
});

describe('formatDay and formatDayTime', () => {
	it('write the date in the install time zone', () => {
		expect(formatDay('2026-12-12T03:00:00Z', 'America/Chicago')).toBe('11 December 2026');
		expect(formatDay('2026-12-12T03:00:00Z', 'UTC')).toBe('12 December 2026');
		expect(formatDayTime('2026-12-12T14:05:00Z', 'America/Chicago')).toBe(
			'12 December 2026, 8:05 AM'
		);
	});
	it('return the input when it is not a time', () => {
		expect(formatDay('nope', 'UTC')).toBe('nope');
		expect(formatDayTime('nope', 'UTC')).toBe('nope');
	});
	it('fall back to UTC for an unknown time zone', () => {
		expect(formatDay('2026-12-12T03:00:00Z', 'Nowhere/Nothing')).toBe('12 December 2026');
	});
});
