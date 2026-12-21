import { describe, expect, it } from 'vitest';
import type { components } from './api/schema';
import { loanFigures } from './accountFigures';

type Loan = components['schemas']['Loan'];
type LoanPayment = components['schemas']['LoanPayment'];

function payment(on: string, future: boolean): LoanPayment {
	return {
		on,
		paidCents: 43033,
		principalCents: 37000,
		interestCents: 6033,
		escrowCents: 0,
		extraCents: 0,
		estimated: future,
		future
	};
}

// The demo car loan: $12,240.40 owed of $22,000.00, $430.33 due on the 5th
// at 6.49% over 60 months, 31 payments left, ending Jul 2029 (estimated).
function carLoan(): Loan {
	const coming: LoanPayment[] = [];
	for (let i = 0; i < 31; i++) {
		const y = 2027 + Math.floor(i / 12);
		const m = String((i % 12) + 1).padStart(2, '0');
		coming.push(payment(`${y}-${m}-05`, true));
	}
	return {
		accountId: 7,
		balanceCents: -1224040,
		balancePredicted: false,
		rateBp: 649,
		paymentCents: 43033,
		escrowCents: 0,
		payments: [payment('2026-12-05', false), ...coming],
		interestPaidCents: 273223,
		interestToComeCents: 108671,
		paidCount: 29,
		estimatedCount: 0,
		endOn: '2029-07-05',
		endOnEstimated: true,
		escrow: [],
		startKnown: true,
		neverPaid: false,
		savingsChoices: []
	};
}

const details = {
	dueDay: 5,
	rateBp: 649,
	paymentCents: 43033,
	termMonths: 60,
	originalCents: 2200000
};

describe('loanFigures', () => {
	it('gives owed, next payment, rate, payoff and interest, with one note each', () => {
		const f = loanFigures(carLoan(), details);
		expect(f.map((x) => x.label)).toEqual(['Owed', 'Next payment', 'Rate', 'Paid off', 'Interest']);
		expect(f.map((x) => x.value)).toEqual([
			'$12,240.40',
			'$430.33',
			'6.49%',
			'Jul 2029',
			'$1,086.71'
		]);
		expect(f.map((x) => x.note)).toEqual([
			'of $22,000.00 borrowed',
			'Due Jan 5, 2027',
			'60 months',
			'31 payments left',
			'$2,732.23 paid'
		]);
		expect(f.map((x) => x.tag)).toEqual([undefined, undefined, undefined, 'Estimate', undefined]);
	});

	it('tags a predicted balance', () => {
		const f = loanFigures({ ...carLoan(), balancePredicted: true }, details);
		expect(f[0]?.tag).toBe('Predicted');
	});

	it('shows a stated end without a tag', () => {
		const f = loanFigures({ ...carLoan(), endOnEstimated: false }, details);
		expect(f[3]?.tag).toBeUndefined();
	});

	it('says Never for a loan its payment never pays off', () => {
		const loan = { ...carLoan(), neverPaid: true, endOn: undefined, payments: [] };
		const f = loanFigures(loan, details);
		expect(f[3]).toEqual({ label: 'Paid off', value: 'Never', note: 'at this payment' });
	});
});
