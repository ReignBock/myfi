import { describe, expect, it } from 'vitest';
import {
	afterAccept,
	afterReject,
	autoConfirmKey,
	autoConfirmShown,
	countText,
	groupSuggestions,
	targetText,
	transactionCount
} from './suggestions.ts';

type Kind = 'bill' | 'payment' | 'transfer' | 'expected';

function s(id: number, transactionId: number, targetKind: Kind, targetId: number, name = 'Target') {
	return {
		id,
		transactionId,
		accountId: 7,
		accountName: 'Everyday',
		postedOn: '2026-12-01',
		amountCents: -12000,
		description: 'CITY ELECTRIC',
		targetKind,
		targetId,
		targetName: name,
		score: 90,
		...(targetKind === 'bill' ? { groupId: 3 } : {})
	};
}

describe('groupSuggestions', () => {
	it('groups suggestions by transaction, keeping the order the server gives', () => {
		const list = [s(1, 20, 'bill', 5), s(2, 20, 'bill', 6), s(3, 10, 'payment', 8)];
		const groups = groupSuggestions(list);
		expect(groups.map((g) => g.transactionId)).toEqual([20, 10]);
		expect(groups[0]!.targets.map((t) => t.id)).toEqual([1, 2]);
		expect(groups[0]).toMatchObject({
			accountId: 7,
			accountName: 'Everyday',
			postedOn: '2026-12-01',
			amountCents: -12000,
			description: 'CITY ELECTRIC'
		});
	});

	it('gives no groups for no suggestions', () => {
		expect(groupSuggestions([])).toEqual([]);
	});
});

describe('transactionCount and countText', () => {
	it('counts transactions waiting, not targets', () => {
		expect(transactionCount([s(1, 20, 'bill', 5), s(2, 20, 'bill', 6), s(3, 10, 'bill', 5)])).toBe(
			2
		);
	});

	it('reads as one or many suggestions', () => {
		expect(countText(1)).toBe('1 suggestion');
		expect(countText(3)).toBe('3 suggestions');
	});
});

describe('targetText', () => {
	it('names each kind of target', () => {
		expect(targetText(s(1, 1, 'bill', 1, 'City Electric'))).toBe('Bill: City Electric');
		expect(targetText(s(1, 1, 'payment', 1, 'Rewards Card'))).toBe('Payment to Rewards Card');
		expect(targetText(s(1, 1, 'transfer', 1, 'Savings'))).toBe('Transfer with Savings');
		expect(targetText(s(1, 1, 'expected', 1, 'Rent'))).toBe('Expected transaction: Rent');
	});
});

describe('afterAccept', () => {
	it("drops the transaction's suggestions and every other one for a target now taken", () => {
		const accepted = s(1, 20, 'bill', 5);
		const list = [
			accepted,
			s(2, 20, 'bill', 6),
			s(3, 10, 'bill', 5),
			s(4, 10, 'bill', 6),
			s(5, 30, 'payment', 8),
			s(6, 40, 'transfer', 9)
		];
		expect(afterAccept(list, accepted).map((x) => x.id)).toEqual([4, 5, 6]);
	});

	it('keeps other suggestions to the same card: a card takes many payments', () => {
		const accepted = s(1, 20, 'payment', 8);
		const list = [accepted, s(2, 10, 'payment', 8)];
		expect(afterAccept(list, accepted).map((x) => x.id)).toEqual([2]);
	});

	it('drops a transfer or expected target once it is used', () => {
		const t = s(1, 20, 'transfer', 9);
		expect(afterAccept([t, s(2, 10, 'transfer', 9)], t)).toEqual([]);
		const e = s(3, 20, 'expected', 11);
		expect(afterAccept([e, s(4, 10, 'expected', 11)], e)).toEqual([]);
	});
});

describe('afterReject', () => {
	it('drops only the rejected suggestion', () => {
		const rejected = s(1, 20, 'bill', 5);
		expect(afterReject([rejected, s(2, 20, 'bill', 6)], rejected).map((x) => x.id)).toEqual([2]);
	});
});

describe('autoConfirmKey', () => {
	it("uses a bill's recurring bill and a payment's account", () => {
		expect(autoConfirmKey(s(1, 1, 'bill', 5), 44)).toEqual({ kind: 'recurring', id: 44 });
		expect(autoConfirmKey(s(1, 1, 'payment', 8))).toEqual({ kind: 'account', id: 8 });
	});

	it('has none for a one-off bill, a transfer or an expected transaction', () => {
		expect(autoConfirmKey(s(1, 1, 'bill', 5))).toBeNull();
		expect(autoConfirmKey(s(1, 1, 'transfer', 9))).toBeNull();
		expect(autoConfirmKey(s(1, 1, 'expected', 11))).toBeNull();
	});
});

describe('autoConfirmShown', () => {
	it('shows the switch when it is on or offered', () => {
		expect(autoConfirmShown({ on: true, offered: true, streak: 3 })).toBe(true);
		expect(autoConfirmShown({ on: false, offered: true, streak: 0 })).toBe(true);
		// On without an offer: a later Reject reset the streak. Turning off stays possible.
		expect(autoConfirmShown({ on: true, offered: false, streak: 0 })).toBe(true);
	});
	it('hides a switch that was never offered', () => {
		expect(autoConfirmShown({ on: false, offered: false, streak: 2 })).toBe(false);
	});
});
