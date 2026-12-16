import { describe, expect, it } from 'vitest';
import {
	amountQuestion,
	changeLabel,
	differenceText,
	exactDollars,
	keepLabel,
	matchText,
	noteBody,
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
	it('says how much more a charge was', () => {
		expect(differenceText(m(-128400, -120000))).toBe('$84.00 more');
	});

	it('says how much less a charge was', () => {
		expect(differenceText(m(-10800, -12000))).toBe('$12.00 less');
	});

	it('is empty for a paid match', () => {
		expect(differenceText(m(-12043, -12000, { state: 'paid' }))).toBe('');
	});

	it('reads money in by its size too', () => {
		expect(differenceText(m(5500, 5000, { state: 'done' }))).toBe('$5.00 more');
		expect(differenceText(m(4500, 5000, { state: 'done' }))).toBe('$5.00 less');
	});

	it('is empty when nothing differs', () => {
		expect(differenceText(m(-5000, -5000, { state: 'done' }))).toBe('');
	});
});

describe('matchText', () => {
	it('gives both amounts and the difference', () => {
		expect(matchText(m(-128400, -120000))).toBe('Paid $1,284.00, expected $1,200.00, $84.00 more');
	});

	it('leaves the difference out of a paid match', () => {
		expect(matchText(m(-4530, -4500, { state: 'paid' }))).toBe('Paid $45.30, expected $45.00');
	});

	it('says received for money in', () => {
		expect(matchText(m(5500, 5000, { state: 'done' }))).toBe(
			'Received $55.00, expected $50.00, $5.00 more'
		);
	});
});

describe('amountQuestion', () => {
	it('asks about next year for a yearly one', () => {
		expect(amountQuestion(m(-128400, -120000, { repeat: 'yearly' }))).toBe(
			"Change next year's expected amount to $1,284.00?"
		);
	});

	it('asks about next month for a monthly one', () => {
		expect(amountQuestion(m(-12150, -12000, { repeat: 'monthly' }))).toBe(
			"Change next month's expected amount to $121.50?"
		);
	});

	it('asks nothing for a one-off one', () => {
		expect(amountQuestion(m(-12150, -12000, { repeat: 'none' }))).toBe('');
	});
});

describe('changeLabel and keepLabel', () => {
	it('name the amount each answer leaves', () => {
		const x = m(-128400, -120000, { state: 'offer' });
		expect(changeLabel(x)).toBe('Change to $1,284.00');
		expect(keepLabel(x)).toBe('Keep $1,200.00');
	});
});

describe('noteBody', () => {
	it('sends a trimmed note', () => {
		expect(noteBody('  The rate went up.  ', undefined)).toBe('The rate went up.');
	});

	it('removes a note emptied', () => {
		expect(noteBody('   ', 'Old note')).toBeNull();
	});

	it('sends nothing when there was no note and none is written', () => {
		expect(noteBody('', undefined)).toBeUndefined();
	});

	it('sends nothing when the note is unchanged', () => {
		expect(noteBody(' Same ', 'Same')).toBeUndefined();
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
