import { describe, expect, it } from 'vitest';
import {
	billChoiceText,
	billFormFromTransaction,
	billFromTransactionInput,
	billLinkControl,
	canLink,
	canSplit,
	linkGroups,
	linkKinds,
	splitLoss,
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
		expect(linkKinds(-500, 'USD')).toEqual(['bill', 'newBill', 'payment', 'transfer']);
		expect(linkKinds(500, 'USD')).toEqual(['transfer']);
	});

	it('offers no shared bill to another currency', () => {
		expect(linkKinds(-500, 'EUR')).toEqual(['payment', 'transfer']);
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
		expect(transferMatches(out, rows).map((r) => r.id)).toEqual([2, 3]);
	});

	it('leaves out pending, expected, and rows in a transfer or bill already', () => {
		const rows = [
			row(2, 50000, '2026-12-05', 'synced', true),
			row(3, 50000, '2026-12-05', 'expected'),
			row(4, 50000, '2026-12-05', 'synced', false, [{ kind: 'transfer', automatic: false }]),
			row(5, 50000, '2026-12-05', 'synced', false, [{ kind: 'bill', automatic: false }]),
			row(6, 50000, '2026-12-05', 'manual', false, [{ kind: 'payment', automatic: false }])
		];
		expect(transferMatches(out, rows).map((r) => r.id)).toEqual([6]);
	});

	it('works from the money in side too', () => {
		expect(transferMatches(row(1, 700), [row(2, -700)]).map((r) => r.id)).toEqual([2]);
	});
});

describe('billChoiceText', () => {
	it('names the payee, date, and amount or expected amount', () => {
		const base = { payee: 'City Electric', date: '2026-12-01' };
		expect(billChoiceText({ ...base, actualCents: 12450 })).toBe(
			'City Electric, Dec 1, 2026, $124.50'
		);
		expect(billChoiceText({ ...base, expectedCents: 12000 })).toBe(
			'City Electric, Dec 1, 2026, expected $120'
		);
		expect(billChoiceText(base)).toBe('City Electric, Dec 1, 2026');
	});
});

describe('billFormFromTransaction', () => {
	const group = {
		id: 3,
		name: 'House',
		currentMonth: '2026-12',
		members: [
			{ id: 10, name: 'A' },
			{ id: 11, name: 'B' }
		]
	};
	const types = [
		{
			id: 5,
			groupId: 3,
			name: 'Household',
			archived: false,
			useCount: 2,
			portions: [
				{ personId: 10, bp: 5000 },
				{ personId: 11, bp: 5000 }
			]
		}
	];

	it('fills the amount, date and payee from the transaction, the owner as payer', () => {
		const t = { amountCents: -4567, postedOn: '2026-12-03', description: '  HARDWARE STORE ' };
		const f = billFormFromTransaction(t, group, types, 11, '2026-12-14');
		expect(f.amount).toBe('45.67');
		expect(f.date).toBe('2026-12-03');
		expect(f.payee).toBe('HARDWARE STORE');
		expect(f.payerId).toBe(11);
		expect(f.billTypeId).toBe(5);
		expect(f.today).toBe('2026-12-14');
	});

	it('cuts a long description to the longest payee', () => {
		const t = { amountCents: -100, postedOn: '2026-12-03', description: 'x'.repeat(100) };
		expect(billFormFromTransaction(t, group, types, 10, '2026-12-14').payee).toHaveLength(80);
	});
});

describe('billFromTransactionInput', () => {
	it('sends the form without an amount: the transaction sets it', () => {
		const form = {
			amount: '45.67',
			payee: ' Hardware ',
			billTypeId: 5,
			payerId: 10,
			date: '2026-12-03',
			comment: '',
			overrideSplit: false,
			portions: [],
			today: '2026-12-14'
		};
		expect(billFromTransactionInput(form, [], 3)).toEqual({
			groupId: 3,
			billTypeId: 5,
			payee: 'Hardware',
			payerId: 10,
			date: '2026-12-03',
			comment: ''
		});
	});
});

describe('splitLoss', () => {
	const portions = [
		{ personId: 1, bp: 5000 },
		{ personId: 2, bp: 5000 }
	];
	const type = { portions } as Parameters<typeof splitLoss>[1];
	const own = [{ personId: 1, bp: 10000 }];

	it('names what a person typed on the split', () => {
		expect(splitLoss({ comment: 'Dinner', portions }, type)).toBe('its comment');
		expect(splitLoss({ comment: '', portions: own }, type)).toBe('its own percentages');
		expect(splitLoss({ comment: 'Dinner', portions: own }, type)).toBe(
			'its comment and its own percentages'
		);
	});

	it('is nothing for a split as the bill type has it', () => {
		expect(splitLoss({ comment: '', portions }, type)).toBeNull();
	});
});

describe('billLinkControl', () => {
	it('gives Undo on an automatic link and Unlink on another, only with the transaction', () => {
		const base = { postedOn: '2026-12-01', amountCents: 100, description: 'X', accountName: 'A' };
		expect(billLinkControl({ ...base, automatic: true, transactionId: 4 })).toBe('Undo');
		expect(billLinkControl({ ...base, automatic: false, transactionId: 4 })).toBe('Unlink');
		expect(billLinkControl({ ...base, automatic: true })).toBeNull();
		expect(billLinkControl({ ...base, automatic: false })).toBeNull();
	});
});

describe('transferSince', () => {
	it('starts the search 3 days before the row, across a month end', () => {
		expect(transferSince('2026-12-05')).toBe('2026-12-02');
		expect(transferSince('2027-03-02')).toBe('2027-02-27');
	});
});
