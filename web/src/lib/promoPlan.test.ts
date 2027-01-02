import { describe, expect, it } from 'vitest';
import {
	canMarkHandled,
	canUndoHandled,
	moveLines,
	needsMark,
	duePromptText,
	dueWhen,
	planRows,
	promotionEditOf,
	promotionRows,
	promotionFromCharge,
	chargePromotionForm,
	promotionUpdateInput,
	warningText
} from './promoPlan';

const warning = {
	promotionName: 'Sofa',
	amountCents: 130000,
	amountUnknown: false,
	predicted: true,
	payoffOn: '2027-11-01',
	endOn: '2028-01-15',
	backInterestCents: 242910,
	ended: false
};

describe('warningText', () => {
	it("names its amounts in the promotion's currency", () => {
		const euros = { ...warning, currency: 'EUR' };
		expect(warningText(euros)).toBe(
			'1,300.00 EUR is left to pay by Nov 1, 2027. If a balance is left on Jan 15, 2028, back-interest is about 2,429.10 EUR.'
		);
		expect(warningText({ ...euros, ended: true })).toBe(
			'Ended Jan 15, 2028 with 1,300.00 EUR left to pay. Back-interest is about 2,429.10 EUR.'
		);
	});

	it('names the amount, the payoff date and the back-interest estimate', () => {
		expect(warningText(warning)).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
	});

	it('says the promotion ended with a balance left', () => {
		expect(warningText({ ...warning, ended: true })).toBe(
			'Ended Jan 15, 2028 with $1,300.00 left to pay. Back-interest is about $2,429.10.'
		);
	});

	it('pays off by the end date without payoff days', () => {
		expect(warningText({ ...warning, payoffOn: undefined })).toBe(
			'$1,300.00 is left to pay by Jan 15, 2028. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
	});

	it('leaves out an unknown amount and a missing back-interest figure', () => {
		const unknown = {
			...warning,
			amountCents: 0,
			amountUnknown: true,
			backInterestCents: undefined
		};
		expect(warningText(unknown)).toBe('Pay off the balance by Nov 1, 2027.');
		expect(warningText({ ...unknown, ended: true })).toBe(
			'Ended Jan 15, 2028 with a balance left.'
		);
	});

	it('says when the payoff date has passed, before the end', () => {
		expect(warningText(warning, '2027-11-02')).toBe(
			'The payoff date passed. $1,300.00 is left to pay by Jan 15, 2028. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
		expect(warningText(warning, '2027-11-01')).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
	});
});

describe('warningText with overdue payments', () => {
	it('says how much of what is left is overdue', () => {
		const part = { ...warning, backInterestCents: undefined, overdueCents: 25000 };
		expect(warningText(part)).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027, $250.00 of it in overdue payments.'
		);
		expect(warningText({ ...part, ended: true })).toBe(
			'Ended Jan 15, 2028 with $1,300.00 left to pay, $250.00 of it in overdue payments.'
		);
	});
	it('says when all of it is', () => {
		expect(warningText({ ...warning, overdueCents: 130000 }, '2027-11-02')).toBe(
			'The payoff date passed. $1,300.00 is left to pay by Jan 15, 2028, all of it in overdue payments. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
	});
});

describe('warningText with the savings check', () => {
	it('says whether the payoff account covers it, right after it', () => {
		expect(
			warningText({
				...warning,
				savingsChecked: true,
				savingsAccountName: 'Rainy Day Savings',
				savingsShortCents: 0
			})
		).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. Rainy Day Savings covers it. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
		expect(
			warningText({
				...warning,
				savingsChecked: true,
				savingsAccountName: 'Rainy Day Savings',
				savingsShortCents: 119988
			})
		).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. Rainy Day Savings is $1,199.88 short of it. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
	});
	it('appends the note when there is no back-interest', () => {
		const bare = {
			...warning,
			backInterestCents: undefined,
			savingsChecked: true,
			savingsAccountName: 'Rainy Day Savings'
		};
		expect(warningText({ ...bare, savingsShortCents: 0 })).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. Rainy Day Savings covers it.'
		);
		expect(warningText({ ...bare, savingsShortCents: 119988 })).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. Rainy Day Savings is $1,199.88 short of it.'
		);
	});
	it('adds nothing when the savings were not checked', () => {
		expect(warningText({ ...warning, savingsChecked: false, savingsShortCents: 0 })).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10.'
		);
		expect(warningText({ ...warning, backInterestCents: undefined })).toBe(
			'$1,300.00 is left to pay by Nov 1, 2027.'
		);
	});
	it('ties the note to the amount left once the promotion ended', () => {
		expect(
			warningText({
				...warning,
				ended: true,
				savingsChecked: true,
				savingsAccountName: 'Rainy Day Savings',
				savingsShortCents: 20000
			})
		).toBe(
			'Ended Jan 15, 2028 with $1,300.00 left to pay. Rainy Day Savings is $200.00 short of it. Back-interest is about $2,429.10.'
		);
	});
	it('names the predicted balance without payoff days, since the check measures that', () => {
		const noDays = {
			...warning,
			payoffOn: undefined,
			backInterestCents: undefined,
			savingsChecked: true,
			savingsAccountName: 'Rainy Day Savings'
		};
		expect(warningText({ ...noDays, savingsShortCents: 20000 })).toBe(
			'$1,300.00 is left to pay by Jan 15, 2028. Rainy Day Savings is $200.00 short of the balance predicted for Jan 15, 2028.'
		);
		expect(warningText({ ...noDays, savingsShortCents: 0 })).toBe(
			'$1,300.00 is left to pay by Jan 15, 2028. Rainy Day Savings covers the balance predicted for Jan 15, 2028.'
		);
	});
});

const plan = {
	accountId: 4,
	promotionId: 9,
	name: 'Sofa',
	purchaseOn: '2025-01-15',
	endOn: '2028-01-15',
	payoffOn: '2027-11-01',
	payoffDays: 75,
	remainingCents: 150000,
	payoffCents: 130000,
	overdueCents: 0,
	amountUnknown: false,
	remainingPredicted: false,
	payoffPredicted: true,
	needsPayoff: true,
	payoffPaid: false,
	ended: false,
	backInterestCents: 242910,
	warnFrom: '2027-10-02'
};

describe('planRows', () => {
	it('lists the end date, days left, payoff date, payoff amount, remaining and back-interest', () => {
		expect(planRows(plan, '2027-10-15', 'USD')).toEqual([
			{ label: 'Ends', value: 'Jan 15, 2028' },
			{ label: 'Days left', value: '92 days' },
			{ label: 'Pay off by', value: 'Nov 1, 2027, 75 days before the end' },
			{ label: 'Payoff amount', value: '$1,300.00', tag: 'Estimate' },
			{ label: 'Owed today', value: '$1,500.00' },
			{ label: 'Back-interest', value: '$2,429.10', tag: 'Estimate' }
		]);
	});

	it("reads its amounts in the account's currency", () => {
		expect(
			planRows(plan, '2027-10-15', 'EUR')
				.slice(3)
				.map((r) => r.value)
		).toEqual(['1,300.00 EUR', '1,500.00 EUR', '2,429.10 EUR']);
	});

	it('marks a predicted remaining balance', () => {
		const rows = planRows(
			{ ...plan, remainingPredicted: true, payoffPredicted: false },
			'2027-10-15',
			'USD'
		);
		expect(rows[3]).toEqual({ label: 'Payoff amount', value: '$1,300.00' });
		expect(rows[4]).toEqual({ label: 'Owed today', value: '$1,500.00', tag: 'Estimate' });
		expect(rows[5]).toEqual({ label: 'Back-interest', value: '$2,429.10', tag: 'Estimate' });
	});

	it('pays off by the end date without payoff days', () => {
		const rows = planRows(
			{ ...plan, payoffOn: undefined, payoffDays: undefined },
			'2027-10-15',
			'USD'
		);
		expect(rows[2]).toEqual({ label: 'Pay off by', value: 'Jan 15, 2028, the end date' });
	});

	it('names no payoff amount without payoff days', () => {
		const none = { ...plan, payoffOn: undefined, payoffDays: undefined, needsPayoff: false };
		expect(planRows({ ...none, payoffCents: 0 }, '2027-10-15', 'USD')[3]).toEqual({
			label: 'Payoff amount',
			value: 'No payoff date set'
		});
		expect(planRows(none, '2027-10-15', 'USD')[3]).toEqual({
			label: 'Payoff amount',
			value: 'No payoff date set'
		});
		expect(planRows({ ...none, payoffCents: 0 }, '2027-10-15', 'USD')[4]).toEqual({
			label: 'Owed today',
			value: '$1,500.00'
		});
	});

	it('shows a paid payoff', () => {
		const paid = { ...plan, payoffPaid: true, payoffCents: 0, needsPayoff: false };
		expect(planRows(paid, '2027-10-15', 'USD')[3]).toEqual({
			label: 'Payoff amount',
			value: 'Paid'
		});
	});

	it('says when the payments clear it, when it ended, and what is unknown', () => {
		const cleared = planRows({ ...plan, payoffCents: 0, needsPayoff: false }, '2028-01-14', 'USD');
		expect(cleared[1]).toEqual({ label: 'Days left', value: '1 day' });
		expect(cleared[3]).toEqual({ label: 'Payoff amount', value: 'None: the payments clear it' });
		const missed = { ...plan, payoffCents: 0, overdueCents: 150000, needsPayoff: false };
		expect(planRows(missed, '2028-01-14', 'USD')[3]).toEqual({
			label: 'Payoff amount',
			value: 'None once the overdue payments are paid'
		});
		const nothing = planRows(
			{ ...plan, payoffCents: 0, remainingCents: 0, needsPayoff: false },
			'2027-11-10',
			'USD'
		);
		expect(nothing[3]).toEqual({ label: 'Payoff amount', value: 'None: nothing is owed' });

		expect(planRows(plan, '2028-01-15', 'USD')[1]).toEqual({
			label: 'Days left',
			value: 'Ends today'
		});
		expect(planRows({ ...plan, ended: true }, '2028-01-16', 'USD')[1]).toEqual({
			label: 'Days left',
			value: 'Ended'
		});

		const unknown = planRows(
			{
				...plan,
				amountUnknown: true,
				payoffCents: 0,
				remainingCents: 0,
				backInterestCents: undefined
			},
			'2027-10-15',
			'USD'
		);
		expect(unknown[3]).toEqual({ label: 'Payoff amount', value: 'Unknown' });
		expect(unknown[4]).toEqual({ label: 'Owed today', value: 'Unknown' });
		expect(unknown[5]).toEqual({
			label: 'Back-interest',
			value: 'Add the purchase amount to see it'
		});
	});
});

describe('dueWhen', () => {
	it('names a payoff apart from a regular payment', () => {
		expect(dueWhen({ dueOn: '2027-11-01', payoff: true })).toBe('Payoff due Nov 1, 2027');
		expect(dueWhen({ dueOn: '2027-11-01', payoff: false })).toBe('Due Nov 1, 2027');
		expect(dueWhen({ dueOn: '2027-11-01', payoff: true }, true)).toBe('Payoff was due Nov 1, 2027');
		expect(dueWhen({ dueOn: '2027-11-01', payoff: false }, true)).toBe('Was due Nov 1, 2027');
		expect(dueWhen({ dueOn: '2027-11-01', payoff: true, promotionName: 'Laptop' })).toBe(
			'Laptop payoff due Nov 1, 2027'
		);
		expect(dueWhen({ dueOn: '2027-11-01', payoff: true, promotionName: 'Laptop' }, true)).toBe(
			'Laptop payoff was due Nov 1, 2027'
		);
	});
});

describe('duePromptText', () => {
	const d = { dueOn: '2026-12-20', overdue: true, payoff: false };

	it('says an overdue payment or payoff is overdue', () => {
		expect(duePromptText(d)).toBe('The Dec 20, 2026 payment is overdue');
		expect(duePromptText({ ...d, payoff: true })).toBe('The Dec 20, 2026 payoff is overdue');
		expect(duePromptText({ ...d, overdueSince: '2026-09-20' })).toBe(
			'Payments are overdue since Sep 20, 2026'
		);
	});

	it("says a covered payoff's date has passed", () => {
		expect(duePromptText({ ...d, overdue: false, payoff: true })).toBe(
			'The Dec 20, 2026 payoff date has passed'
		);
	});
});

describe('canMarkHandled', () => {
	const item = {
		dueOn: '2027-04-05',
		overdue: false,
		handled: false,
		payoff: true,
		promotionId: 3
	};
	it('offers a past card payoff even when a payment covered it', () => {
		expect(canMarkHandled(item, '2027-04-06')).toBe(true);
		expect(canMarkHandled(item, '2027-04-05')).toBe(false);
		expect(canMarkHandled({ ...item, handled: true }, '2027-04-06')).toBe(false);
		expect(canMarkHandled({ ...item, promotionId: undefined }, '2027-04-06')).toBe(false);
		expect(canMarkHandled({ ...item, payoff: false, promotionId: undefined }, '2027-04-06')).toBe(
			false
		);
		expect(canMarkHandled({ ...item, overdue: true, payoff: false }, '2027-04-06')).toBe(true);
	});
});

describe('needsMark', () => {
	it('leaves out a paid due date whose payment can count for another one', () => {
		const paid = { dueOn: '2026-11-15', overdue: false, handled: false, payoff: false };
		expect(needsMark({ ...paid, overdue: true }, '2026-12-10')).toBe(true);
		expect(needsMark({ ...paid, movable: true } as typeof paid, '2026-12-10')).toBe(false);
		expect(canMarkHandled(paid, '2026-12-10')).toBe(false);
		expect(canMarkHandled({ ...paid, movable: true }, '2026-12-10')).toBe(true);
	});
});

describe('moveLines', () => {
	const dec9 = {
		postedOn: '2026-12-09',
		amountCents: 185000,
		yours: true,
		countsFor: ['2026-11-15']
	};
	it('names each payment and the due dates it then counts for', () => {
		expect(
			moveLines([
				dec9,
				{ ...dec9, postedOn: '2027-01-09', yours: false, countsFor: ['2026-11-15', '2026-12-15'] },
				{ ...dec9, postedOn: '2027-01-10', countsFor: [] }
			])
		).toEqual([
			'Your Dec 9, 2026 payment then counts for Nov 15, 2026.',
			'The Jan 9, 2027 payment then counts for Nov 15, 2026 and Dec 15, 2026.',
			'Your Jan 10, 2027 payment then counts for no due date.'
		]);
	});
	it('says payments of one day that move alike once', () => {
		expect(moveLines([dec9, { ...dec9, amountCents: 5000 }])).toEqual([
			'Your 2 payments of Dec 9, 2026 then count for Nov 15, 2026.'
		]);
	});
});

describe('canUndoHandled', () => {
	it('takes a mark back until its month is settled, but none that a moved bill made', () => {
		expect(canUndoHandled({ handled: true })).toBe(true);
		expect(canUndoHandled({ handled: false })).toBe(false);
		expect(canUndoHandled({ handled: true, settled: true })).toBe(false);
		expect(canUndoHandled({ handled: true, moved: true })).toBe(false);
	});
});

describe('promotion payoff settings', () => {
	const saved = {
		id: 9,
		accountId: 4,
		name: 'Sofa',
		purchaseOn: '2025-01-15',
		endOn: '2028-01-15',
		paymentCents: 5000,
		postPromoRateBp: 2699,
		balanceCents: -150000,
		balanceOn: '2027-10-01',
		purchaseCents: 300000,
		payoffDays: 75
	};

	it('fills the form from the saved promotion', () => {
		expect(promotionEditOf(saved)).toEqual({ name: 'Sofa', purchase: '3000.00', payoffDays: '75' });
		// A saved promotion without payoff days keeps none: no 30 is filled in.
		expect(promotionEditOf({ ...saved, purchaseCents: undefined, payoffDays: undefined })).toEqual({
			name: 'Sofa',
			purchase: '',
			payoffDays: ''
		});
	});

	it("reads a promotion's purchase, payment and later rate as rows", () => {
		expect(promotionRows(saved, 'USD')).toEqual([
			{ label: 'Bought', value: 'Jan 15, 2025 for $3,000' },
			{ label: 'Payment', value: '$50 each due date' },
			{ label: 'Rate after', value: '26.99%' }
		]);
		expect(promotionRows({ ...saved, purchaseCents: undefined }, 'USD')[0]).toEqual({
			label: 'Bought',
			value: 'Jan 15, 2025'
		});
		expect(
			promotionRows(saved, 'EUR')
				.slice(0, 2)
				.map((r) => r.value)
		).toEqual(['Jan 15, 2025 for 3,000 EUR', '50 EUR each due date']);
	});

	it('sends values, and clears what was left blank', () => {
		expect(
			promotionUpdateInput({ name: ' Living room sofa ', purchase: '3,000', payoffDays: '75' })
		).toEqual({
			update: { name: 'Living room sofa', purchaseCents: 300000, payoffDays: 75 }
		});
		expect(promotionUpdateInput({ name: 'Sofa', purchase: '3000', payoffDays: ' ' })).toEqual({
			update: { name: 'Sofa', purchaseCents: 300000, clearPayoffDays: true }
		});
	});

	it('names fields that do not parse', () => {
		expect(promotionUpdateInput({ name: ' ', purchase: '', payoffDays: '0' })).toEqual({
			errors: {
				name: 'Enter a name.',
				purchase: 'Enter an amount like 12.50.',
				payoffDays: 'Enter 1 to 1095 days.'
			}
		});
		expect(promotionUpdateInput({ name: 'Sofa', purchase: '1', payoffDays: '1096' })).toEqual({
			errors: { payoffDays: 'Enter 1 to 1095 days.' }
		});
	});
});

describe('promotionFromCharge', () => {
	const charge = { id: 45, description: 'ELECTRONICS DEPOT', amountCents: -129999 };
	it('fills the name and what is owed from the charge, and pays off 30 days before the end', () => {
		expect(chargePromotionForm(charge)).toEqual({
			name: 'ELECTRONICS DEPOT',
			endOn: '',
			payment: '',
			postRate: '',
			owed: '1299.99',
			payoffDays: '30'
		});
	});
	it('sends the charge and only what it does not hold', () => {
		const f = {
			...chargePromotionForm(charge),
			endOn: '2028-06-05',
			payment: '72.23',
			postRate: '29.99',
			payoffDays: ''
		};
		expect(promotionFromCharge(charge, f)).toEqual({
			body: {
				transactionId: 45,
				name: 'ELECTRONICS DEPOT',
				endOn: '2028-06-05',
				paymentCents: 7223,
				postPromoRateBp: 2999,
				balanceCents: 129999
			}
		});
		expect(promotionFromCharge(charge, { ...f, name: ' TV ', payoffDays: '30' })).toEqual({
			body: {
				transactionId: 45,
				name: 'TV',
				endOn: '2028-06-05',
				paymentCents: 7223,
				postPromoRateBp: 2999,
				balanceCents: 129999,
				payoffDays: 30
			}
		});
	});
	it('takes a $0 payment', () => {
		const f = {
			...chargePromotionForm(charge),
			endOn: '2028-06-05',
			payment: '0',
			postRate: '29.99'
		};
		const r = promotionFromCharge(charge, f);
		expect(r).toHaveProperty('body.paymentCents', 0);
		expect(r).toHaveProperty('body.payoffDays', 30);
	});
	it('names each field that does not parse', () => {
		expect(promotionFromCharge(charge, { ...chargePromotionForm(charge), name: ' ' })).toEqual({
			errors: {
				name: 'Enter a name.',
				endOn: 'Enter the end date.',
				payment: 'Enter an amount like 12.50.',
				postRate: 'Enter a percentage from 0 to 100, like 33.33.'
			}
		});
	});
});
