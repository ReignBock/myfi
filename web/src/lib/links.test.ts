import { describe, expect, it } from 'vitest';
import {
	billChoiceText,
	billToSplit,
	canLink,
	canMakeBill,
	canSplit,
	linkGroups,
	dueChoiceText,
	entryChoiceText,
	linkBills,
	linkDues,
	linkKinds,
	nearestBill,
	nearestDue,
	transferSince,
	transferMatches
} from './links.ts';

type Source = 'synced' | 'manual' | 'expected';

function row(
	id: number,
	amountCents: number,
	postedOn = '2026-12-05',
	source: Source = 'synced',
	pending = false,
	links: { kind: 'bill' | 'payment' | 'transfer'; automatic: boolean }[] = []
) {
	return { id, accountId: 1, amountCents, postedOn, description: 'Row', source, pending, links };
}

describe('canLink', () => {
	it('lets people with edit rights link a posted row with no link', () => {
		expect(canLink(row(1, -500), true)).toBe(true);
		expect(canLink(row(1, -500, '2026-12-05', 'manual'), true)).toBe(true);
	});

	it('never offers it without edit rights', () => {
		expect(canLink(row(1, -500), false)).toBe(false);
	});

	it('never offers it on a pending or expected row, or one already linked', () => {
		expect(canLink(row(1, -500, '2026-12-05', 'synced', true), true)).toBe(false);
		expect(canLink(row(1, -500, '2026-12-05', 'expected'), true)).toBe(false);
		const linked = row(1, -500, '2026-12-05', 'synced', false, [
			{ kind: 'payment', automatic: false }
		]);
		expect(canLink(linked, true)).toBe(false);
	});
});

describe('canSplit', () => {
	it('offers it on unlinked money out when there is a group to split with', () => {
		expect(canSplit(row(1, -500), true, 1, 'USD')).toBe(true);
		expect(canSplit(row(1, -500), true, 0, 'USD')).toBe(false);
	});

	it('never offers it on another currency: groups count in US dollars', () => {
		expect(canSplit(row(1, -500), true, 1, 'EUR')).toBe(false);
	});

	it('never offers it on money in, or on a row that cannot be linked', () => {
		expect(canSplit(row(1, 500), true, 1, 'USD')).toBe(false);
		expect(canSplit(row(1, -500), false, 1, 'USD')).toBe(false);
		expect(canSplit(row(1, -500, '2026-12-05', 'synced', true), true, 1, 'USD')).toBe(false);
	});
});

describe('linkKinds', () => {
	it('offers money out every kind of link, money in only a transfer', () => {
		expect(linkKinds(-500)).toEqual(['bill', 'payment', 'transfer']);
		expect(linkKinds(500)).toEqual(['transfer']);
		expect(linkKinds(-500, true)).toEqual(['expected', 'bill', 'payment', 'transfer']);
		expect(linkKinds(500, true)).toEqual(['expected', 'transfer']);
	});
});

describe('canMakeBill', () => {
	it('offers it on unlinked money out', () => {
		expect(canMakeBill(row(1, -500), true)).toBe(true);
		expect(canMakeBill(row(1, 500), true)).toBe(false);
		expect(canMakeBill(row(1, -500), false)).toBe(false);
		expect(canMakeBill(row(1, -500, '2026-12-05', 'expected'), true)).toBe(false);
	});
});

describe('billToSplit', () => {
	it('is the bill that the server says can be split', () => {
		expect(billToSplit([{}, { billId: 7, canSplit: true }])).toBe(7);
		expect(billToSplit([{ billId: 7 }])).toBeNull();
		expect(billToSplit([])).toBeNull();
	});
});

describe('the bills a transaction can pay', () => {
	type Bill = Parameters<typeof linkBills>[0][number];
	type Due = Parameters<typeof linkDues>[0][number];
	const bill = (id: number, name: string, over: object = {}) =>
		({
			id,
			name,
			kind: 'bill',
			currency: 'USD',
			dueCurrencies: ['USD'],
			can: { change: true },
			...over
		}) as unknown as Bill;
	const due = (on: string, status: string, over: object = {}) =>
		({
			scheduledOn: on,
			dueOn: on,
			currency: 'USD',
			status,
			settled: false,
			...over
		}) as unknown as Due;
	const groups = [
		{ id: 1, members: [{ id: 10 }, { id: 11 }] },
		{ id: 2, members: [{ id: 11 }] }
	];

	it('lists by name those the person can change, or that a group with the owner splits', () => {
		const list = [
			bill(1, 'Water'),
			bill(2, 'Phone'),
			bill(3, 'Shared', { split: { groupId: 1 }, can: { change: false } }),
			bill(4, 'Other group', { split: { groupId: 2 } }),
			bill(5, 'Seen only', { can: { change: false } }),
			bill(6, 'Split bill', { nameHidden: true }),
			bill(7, 'Loan', { kind: 'loan' }),
			bill(8, 'Euro', { currency: 'EUR', dueCurrencies: ['EUR'] })
		];
		expect(linkBills(list, groups, 10, 'USD').map((b) => b.id)).toEqual([2, 3, 1]);
	});

	it('starts on the bill nearest in amount and its unpaid due date nearest in time', () => {
		const list = [bill(1, 'A', { expectedCents: 9000 }), bill(2, 'B', { expectedCents: 5100 })];
		expect(nearestBill({ amountCents: -5000 }, list)?.id).toBe(2);
		expect(nearestBill({ amountCents: -5000 }, [])).toBeNull();
		// One with something left to pay comes before a nearer one that is paid.
		const open = bill(3, 'C', { expectedCents: 9000, next: { expectedCents: 8000 } });
		expect(nearestBill({ amountCents: -5000 }, [...list, open])?.id).toBe(3);
		expect(linkBills([...list, open], groups, 10, 'USD').map((b) => b.id)).toEqual([3, 1, 2]);
		const dues = [
			due('2026-10-05', 'overdue', { settled: true }),
			due('2026-11-05', 'overdue'),
			due('2026-12-05', 'paid'),
			due('2027-01-05', 'notPaid')
		];
		expect(linkDues(dues, 'USD').map((d) => d.dueOn)).toEqual([
			'2027-01-05',
			'2026-12-05',
			'2026-11-05'
		]);
		expect(nearestDue({ postedOn: '2026-12-06' }, linkDues(dues, 'USD'))?.dueOn).toBe('2027-01-05');
		expect(nearestDue({ postedOn: '2026-12-06' }, [dues[2]!])?.dueOn).toBe('2026-12-05');
	});

	it('offers a due date only to money in its own currency', () => {
		const dues = [due('2026-10-05', 'overdue'), due('2026-11-05', 'overdue', { currency: 'EUR' })];
		expect(linkDues(dues, 'USD').map((d) => d.dueOn)).toEqual(['2026-10-05']);
		expect(linkDues(dues, 'EUR').map((d) => d.dueOn)).toEqual(['2026-11-05']);
	});

	it('offers no payment of a card as a due date', () => {
		const dues = [due('2026-11-18', 'paid', { paymentNumber: 1 }), due('2026-11-20', 'paid')];
		expect(linkDues(dues, 'USD').map((d) => d.dueOn)).toEqual(['2026-11-20']);
	});

	it('lists a bill in another currency that kept a due date in this one', () => {
		const list = [
			// Its next due date is not in dollars.
			bill(1, 'Once in dollars', {
				currency: 'EUR',
				dueCurrencies: ['EUR', 'USD'],
				next: { currency: 'EUR' }
			}),
			bill(2, 'Euros', { currency: 'EUR', dueCurrencies: ['EUR'] }),
			bill(3, 'Dollars only', { currency: 'EUR', dueCurrencies: ['USD'] })
		];
		expect(linkBills(list, groups, 10, 'USD').map((b) => b.id)).toEqual([1, 3]);
		expect(linkBills(list, groups, 10, 'EUR').map((b) => b.id)).toEqual([1, 2]);
	});

	it('names an entry of an ended split by its group', () => {
		const e = { groupName: 'Home', name: 'Power', date: '2026-12-05', expectedCents: 12000 };
		expect(entryChoiceText(e)).toBe('Power, Home, Dec 5, 2026, expected $120');
		expect(entryChoiceText({ ...e, expectedCents: undefined })).toBe('Power, Home, Dec 5, 2026');
	});

	it('tells bills of one name apart by when they are due', () => {
		const once = bill(1, 'Water', { repeat: 'never', firstOn: '2026-11-20' });
		const monthly = bill(2, 'Water', { repeat: 'monthly', firstOn: '2026-12-20' });
		const list = [once, monthly, bill(3, 'Phone')];
		expect(list.map((b) => billChoiceText(b, list))).toEqual([
			'Water, Nov 20, 2026',
			'Water, monthly on the 20th',
			'Phone'
		]);
	});

	it('names a due date by its day, amount and status', () => {
		expect(dueChoiceText(due('2026-12-05', 'overdue', { expectedCents: 12000 }))).toBe(
			'Dec 5, 2026, expected $120, overdue'
		);
		expect(dueChoiceText(due('2026-12-05', 'paid', { actualCents: 12450 }))).toBe(
			'Dec 5, 2026, $124.50, paid'
		);
	});
});

describe('linkGroups', () => {
	const groups = [
		{
			id: 1,
			name: 'House',
			members: [
				{ id: 10, name: 'A' },
				{ id: 11, name: 'B' }
			]
		},
		{ id: 2, name: 'Trip', members: [{ id: 11, name: 'B' }] }
	];

	it("keeps only groups the account's owner is in", () => {
		expect(linkGroups(groups, 10).map((g) => g.id)).toEqual([1]);
		expect(linkGroups(groups, 11).map((g) => g.id)).toEqual([1, 2]);
		expect(linkGroups(groups, 12)).toEqual([]);
	});
});

describe('transferMatches', () => {
	const out = row(1, -50000, '2026-12-05');

	it('finds the opposite amount on posted rows at most 3 days apart', () => {
		const rows = [
			row(2, 50000, '2026-12-08'),
			row(3, 50000, '2026-12-02'),
			row(4, 50000, '2026-12-09'),
			row(5, 50000, '2026-12-01'),
			row(6, 49999, '2026-12-05'),
			row(7, -50000, '2026-12-05')
		];
		expect(transferMatches(out, rows, true).map((r) => r.id)).toEqual([2, 3]);
	});

	it('takes any money the other way between two currencies', () => {
		const rows = [
			row(2, 54000, '2026-12-05'),
			row(3, -54000, '2026-12-05'),
			row(4, 54000, '2026-12-09')
		];
		expect(transferMatches(out, rows, false).map((r) => r.id)).toEqual([2]);
	});

	it('leaves out pending, expected, and rows in a transfer or bill already', () => {
		const rows = [
			row(2, 50000, '2026-12-05', 'synced', true),
			row(3, 50000, '2026-12-05', 'expected'),
			row(4, 50000, '2026-12-05', 'synced', false, [{ kind: 'transfer', automatic: false }]),
			row(5, 50000, '2026-12-05', 'synced', false, [{ kind: 'bill', automatic: false }]),
			row(6, 50000, '2026-12-05', 'manual', false, [{ kind: 'payment', automatic: false }])
		];
		expect(transferMatches(out, rows, true).map((r) => r.id)).toEqual([6]);
	});

	it('works from the money in side too', () => {
		expect(transferMatches(row(1, 700), [row(2, -700)], true).map((r) => r.id)).toEqual([2]);
	});
});

describe('transferSince', () => {
	it('starts the search 3 days before the row, across a month end', () => {
		expect(transferSince('2026-12-05')).toBe('2026-12-02');
		expect(transferSince('2027-03-02')).toBe('2027-02-27');
	});
});
