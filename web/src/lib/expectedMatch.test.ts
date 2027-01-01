import { describe, expect, it } from 'vitest';
import {
	answerFor,
	differenceText,
	exactDollars,
	expectLabel,
	keepLabel,
	matchFigures,
	offerLead,
	showsUndo
} from './expectedMatch';
import type { components } from './api/schema';

type ExpectedMatch = components['schemas']['ExpectedMatch'];

/** A match of actual against expected, both with the bank's sign. */
function m(actual: number, expected: number, more: Partial<ExpectedMatch> = {}): ExpectedMatch {
	return {
		description: 'Car insurance',
		expectedOn: '2026-12-13',
		expectedCents: expected,
		differenceCents: actual - expected,
		repeat: 'yearly',
		automatic: true,
		state: 'different',
		undoable: true,
		amountOffer: false,
		pay: false,
		bill: false,
		...more
	};
}

describe('exactDollars', () => {
	it('always shows cents, and drops the sign', () => {
		expect(exactDollars(128400)).toBe('$1,284.00');
		expect(exactDollars(-4530)).toBe('$45.30');
		expect(exactDollars(5)).toBe('$0.05');
	});
});

describe('differenceText', () => {
	it('says how much more a charge was than expected', () => {
		expect(differenceText(m(-128400, -120000), 'USD')).toBe('$84.00 more than expected');
	});

	it('says how much less a charge was', () => {
		expect(differenceText(m(-10800, -12000), 'USD')).toBe('$12.00 less than expected');
	});

	it('says paid as expected within 1%', () => {
		expect(differenceText(m(-12043, -12000, { state: 'paid' }), 'USD')).toBe('Paid as expected');
	});

	it('reads money in by its size too', () => {
		expect(differenceText(m(5500, 5000, { state: 'done' }), 'USD')).toBe(
			'$5.00 more than expected'
		);
		expect(differenceText(m(4500, 5000, { state: 'done' }), 'USD')).toBe(
			'$5.00 less than expected'
		);
	});

	it('says as expected when nothing differs', () => {
		expect(differenceText(m(-5000, -5000, { state: 'done' }), 'USD')).toBe('Paid as expected');
		expect(differenceText(m(5000, 5000, { state: 'done' }), 'USD')).toBe('Received as expected');
	});
});

describe('matchFigures', () => {
	it('lists expected, paid, and the difference', () => {
		expect(matchFigures(m(-128400, -120000), 'USD')).toEqual([
			{ term: 'Expected', value: '$1,200.00' },
			{ term: 'Paid', value: '$1,284.00' },
			{ term: 'Difference', value: '$84.00 more than expected' }
		]);
	});

	it('says them in the currency of the account', () => {
		const euros = m(-5500, -4500);
		expect(matchFigures(euros, 'EUR').map((f) => f.value)).toEqual([
			'45.00 EUR',
			'55.00 EUR',
			'10.00 EUR more than expected'
		]);
		expect(expectLabel(euros, 'EUR')).toBe('Expect 55.00 EUR');
		expect(keepLabel(euros, 'EUR')).toBe('Keep 45.00 EUR');
	});

	it('says received for money in', () => {
		expect(matchFigures(m(5500, 5000, { state: 'done' }), 'USD')[1]).toEqual({
			term: 'Received',
			value: '$55.00'
		});
	});
});

describe('answerFor', () => {
	it('asks for the amount on a repeating one that waits, in one step', () => {
		expect(answerFor(m(-128400, -120000, { amountOffer: true }), true)).toBe('amount');
		expect(answerFor(m(-128400, -120000, { state: 'offer', amountOffer: true }), true)).toBe(
			'amount'
		);
	});

	it('asks for Got it when there is no amount to choose', () => {
		expect(answerFor(m(-5200, -5000, { repeat: 'none' }), true)).toBe('gotIt');
	});

	it('asks nothing when paid, done, or without edit rights', () => {
		expect(answerFor(m(-4530, -4500, { state: 'paid' }), true)).toBeNull();
		expect(answerFor(m(-128400, -120000, { state: 'done' }), true)).toBeNull();
		expect(answerFor(m(-128400, -120000, { amountOffer: true }), false)).toBeNull();
	});
});

describe('the amount answer', () => {
	it('names the next date and the amount each choice leaves', () => {
		const x = m(-128400, -120000, { amountOffer: true });
		expect(offerLead(x)).toBe("Next year's Car insurance");
		expect(offerLead(m(-12150, -12000, { repeat: 'monthly' }))).toBe("Next month's Car insurance");
		expect(expectLabel(x, 'USD')).toBe('Expect $1,284.00');
		expect(keepLabel(x, 'USD')).toBe('Keep $1,200.00');
	});
});

describe('showsUndo', () => {
	it('shows Undo link on the account screen for every state', () => {
		for (const state of ['paid', 'different', 'offer', 'done'] as const) {
			expect(showsUndo(m(-1, -1, { state }), 'account', true)).toBe(true);
		}
	});

	it('shows it in step 3 only while the difference waits for Got it', () => {
		expect(showsUndo(m(-1, -1, { state: 'different' }), 'step', true)).toBe(true);
		expect(showsUndo(m(-1, -1, { state: 'paid' }), 'step', true)).toBe(false);
		expect(showsUndo(m(-1, -1, { state: 'offer' }), 'step', true)).toBe(false);
		expect(showsUndo(m(-1, -1, { state: 'done' }), 'step', true)).toBe(false);
	});

	it('never shows it on an older match of a repeating expected transaction', () => {
		const older = { state: 'different', undoable: false } as const;
		expect(showsUndo(m(-1, -1, older), 'account', true)).toBe(false);
		expect(showsUndo(m(-1, -1, older), 'step', true)).toBe(false);
	});

	it('never shows it without edit rights', () => {
		expect(showsUndo(m(-1, -1, { state: 'different' }), 'account', false)).toBe(false);
		expect(showsUndo(m(-1, -1, { state: 'different' }), 'step', false)).toBe(false);
	});
});
