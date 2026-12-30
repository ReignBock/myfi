import { describe, expect, it } from 'vitest';
import {
	afterAccept,
	afterReject,
	autoConfirmKey,
	autoConfirmShown,
	countText,
	differenceText,
	groupSuggestions,
	questionParts,
	waitingText,
	targetText,
	transactionCount
} from './suggestions.ts';

type Kind = 'bill' | 'payment' | 'transfer' | 'expected' | 'pay';

function s(id: number, transactionId: number, targetKind: Kind, targetId: number, name = 'Target') {
	return {
		id,
		transactionId,
		accountId: 7,
		accountName: 'Everyday',
		postedOn: '2026-12-01',
		amountCents: -12000,
		currency: 'USD',
		description: 'CITY ELECTRIC',
		targetKind,
		targetId,
		targetName: name,
		otherSide: false,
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
		expect(targetText({ ...s(1, 1, 'transfer', 1, 'Car loan'), linked: true })).toBe(
			'Payment added manually to Car loan'
		);
		expect(targetText(s(1, 1, 'expected', 1, 'Rent'))).toBe('Expected transaction: Rent');
		expect(targetText(s(1, 1, 'pay', 1, 'Salary'))).toBe('Pay: Salary');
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

	it('drops a due date once it is paid, and keeps another of the same bill', () => {
		const paid = { ...s(1, 20, 'bill', 5), billId: 9 };
		const same = { ...s(2, 10, 'bill', 5), billId: 9 };
		const next = { ...s(3, 10, 'bill', 6), billId: 9 };
		expect(afterAccept([paid, same, next], paid)).toEqual([next]);
	});

	it('drops a transfer or expected target once it is used', () => {
		const t = s(1, 20, 'transfer', 9);
		expect(afterAccept([t, s(2, 10, 'transfer', 9)], t)).toEqual([]);
		const e = s(3, 20, 'expected', 11);
		expect(afterAccept([e, s(4, 10, 'expected', 11)], e)).toEqual([]);
		// Each deposit can be another date of the same pay.
		const p = s(5, 20, 'pay', 11);
		const other = s(6, 10, 'pay', 11);
		expect(afterAccept([p, other], p)).toEqual([other]);
	});
});

describe('afterReject', () => {
	it('drops only the rejected suggestion', () => {
		const rejected = s(1, 20, 'bill', 5);
		expect(afterReject([rejected, s(2, 20, 'bill', 6)], rejected).map((x) => x.id)).toEqual([2]);
	});
});

describe('autoConfirmKey', () => {
	it("uses the bill, or a payment's account", () => {
		const bill = { ...s(1, 1, 'bill', 5), billId: 44 };
		expect(autoConfirmKey(bill)).toEqual({ kind: 'bill', id: 44 });
		expect(autoConfirmKey(s(1, 1, 'payment', 8))).toEqual({ kind: 'account', id: 8 });
	});

	it('has none for a bill that does not open, a transfer or an expected transaction', () => {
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

describe('waitingText', () => {
	it('counts what waits', () => {
		expect(waitingText(0)).toBe('No suggestions waiting');
		expect(waitingText(1)).toBe('1 suggestion waiting');
		expect(waitingText(3)).toBe('3 suggestions waiting');
	});
});
describe('questionParts', () => {
	it('sets the name apart from the words around it', () => {
		expect(questionParts(s(1, 1, 'bill', 1, 'City Utilities'))).toEqual({
			before: 'Is this your ',
			name: 'City Utilities',
			after: ' bill?'
		});
		expect(questionParts(s(1, 1, 'payment', 1, 'Is this a bill'))).toEqual({
			before: 'Is this a payment to ',
			name: 'Is this a bill',
			after: '?'
		});
	});

	it('asks one question per kind of target', () => {
		const ask = (kind: Kind, name: string) => {
			const q = questionParts(s(1, 1, kind, 1, name));
			return q.before + q.name + q.after;
		};
		expect(ask('transfer', 'Rainy Day')).toBe('Is this a transfer to Rainy Day?');
		const typed = questionParts({ ...s(1, 1, 'transfer', 1, 'Car loan'), linked: true });
		expect(typed.before + typed.name + typed.after).toBe(
			'Is this the payment added manually to Car loan?'
		);
		expect(ask('expected', 'Gym membership')).toBe('Is this the expected Gym membership?');
		expect(ask('pay', 'Salary')).toBe('Is this your pay, Salary?');
	});
});

describe('differenceText', () => {
	// A transaction of -$120 on December 1.
	const at = (
		targetKind: Kind,
		targetAmountCents: number | undefined,
		targetOn: string | undefined
	) => ({ ...s(1, 1, targetKind, 1), targetAmountCents, targetOn });

	it('says the same amount and the same day', () => {
		expect(differenceText(at('bill', 12000, '2026-12-01'))).toBe('Same amount, same day');
	});

	it('counts one day, and more days', () => {
		expect(differenceText(at('transfer', 12000, '2026-12-02'))).toBe('Same amount, 1 day apart');
		expect(differenceText(at('transfer', 12000, '2026-11-22'))).toBe('Same amount, 9 days apart');
	});

	it('says how much less or more, compared with what the match compares', () => {
		expect(differenceText(at('payment', 15580, '2026-12-10'))).toBe(
			'$35.80 less than the amount due, 9 days apart'
		);
		expect(differenceText(at('bill', 10800, '2026-12-01'))).toBe(
			'$12.00 more than the bill, same day'
		);
		expect(differenceText(at('expected', 11999, '2026-12-03'))).toBe(
			'$0.01 more than the expected amount, 2 days apart'
		);
	});

	it('says the difference in the currency of the transaction', () => {
		expect(differenceText({ ...at('bill', 10800, '2026-12-01'), currency: 'EUR' })).toBe(
			'12.00 EUR more than the bill, same day'
		);
	});

	it('compares a partly paid amount due with what is left to pay', () => {
		// $100 due, $35 paid: $65 left, and the charge is $120.
		const paid = { ...at('payment', 10000, '2026-12-01'), paidCents: 3500 };
		expect(differenceText(paid)).toBe('$55.00 more than what is left to pay, same day');
		const exact = { ...at('payment', 15500, '2026-12-01'), paidCents: 3500 };
		expect(differenceText(exact)).toBe('Same amount, same day');
		const none = { ...at('payment', 15000, '2026-12-01'), paidCents: 0 };
		expect(differenceText(none)).toBe('$30.00 less than the amount due, same day');
	});

	it('has nothing to say without a target date or amount', () => {
		expect(differenceText(at('payment', undefined, undefined))).toBeNull();
	});
});
