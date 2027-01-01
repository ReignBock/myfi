import { describe, expect, it } from 'vitest';
import type { components } from './api/schema';
import {
	cardFigures,
	cardTabs,
	loanTabs,
	promotionTabs,
	checkingFigures,
	loanFigures,
	overviewFigures,
	promotionFigures,
	savingsFigures
} from './accountFigures';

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
		const f = loanFigures(carLoan(), details, 'USD');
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

	it('is in the currency of the loan', () => {
		const f = loanFigures(carLoan(), details, 'EUR');
		expect([f[0]?.value, f[0]?.note, f[1]?.value]).toEqual([
			'12,240.40 EUR',
			'of 22,000.00 EUR borrowed',
			'430.33 EUR'
		]);
	});

	it('tags a predicted balance', () => {
		const f = loanFigures({ ...carLoan(), balancePredicted: true }, details, 'USD');
		expect(f[0]?.tag).toBe('Estimate');
	});

	it('shows a stated end without a tag', () => {
		const f = loanFigures({ ...carLoan(), endOnEstimated: false }, details, 'USD');
		expect(f[3]?.tag).toBeUndefined();
	});

	it('says Never for a loan its payment never pays off', () => {
		const loan = { ...carLoan(), neverPaid: true, endOn: undefined, payments: [] };
		const f = loanFigures(loan, details, 'USD');
		expect(f[3]).toEqual({ label: 'Paid off', value: 'Never', note: 'at this payment' });
	});
});

type Account = components['schemas']['Account'];
type Savings = components['schemas']['Savings'];
type Due = components['schemas']['Due'];
type CoveragePayoff = components['schemas']['CoveragePayoff'];

function account(over: Partial<Account>): Account {
	return {
		id: 3,
		ownerId: 1,
		ownerName: 'Jordan',
		bankName: 'Example Bank',
		name: 'Account',
		shownName: 'Account',
		kind: 'checking',
		kindConfirmed: true,
		currency: 'USD',
		manual: true,
		hidden: false,
		balanceCents: 0,
		predicted: false,
		rights: 'owner',
		...over
	} as Account;
}

function due(over: Partial<Due>): Due {
	return {
		accountId: 3,
		accountName: 'Account',
		kind: 'card',
		dueOn: '2027-01-15',
		amountCents: 4500,
		paidCents: 0,
		covered: false,
		overdue: false,
		handled: false,
		predicted: false,
		sinceOn: '2026-12-16',
		payoff: false,
		...over
	};
}

const notes = (fs: { note?: string }[]) => fs.map((f) => f.note ?? '');

describe('savingsFigures', () => {
	it('shows Rainy Day Savings: balance, rate since, interest this year', () => {
		const a = account({
			kind: 'savings',
			name: 'Rainy Day Savings',
			balanceCents: 100000,
			availableCents: 100000
		});
		const s = {
			accountId: 3,
			manual: true,
			rates: [{ fromOn: '2026-11-01', rateBp: 390 }],
			current: { fromOn: '2026-11-01', rateBp: 390 },
			year: 2026,
			months: [],
			yearTotalCents: 1461,
			years: [2026],
			check: { ran: false, estimated: false }
		} as unknown as Savings;
		const f = savingsFigures(a, s);
		expect(f.map((x) => x.label)).toEqual(['Balance', 'Rate', 'Interest in 2026']);
		expect(f.map((x) => x.value)).toEqual(['$1,000.00', '3.90% APY', '$14.61']);
		expect(notes(f)).toEqual(['Available $1,000.00', 'Since Nov 1, 2026', '']);
	});

	it('shows No rate before one is set', () => {
		const a = account({ kind: 'savings', balanceCents: 5000 });
		const s = {
			rates: [],
			year: 2026,
			months: [],
			yearTotalCents: 0,
			years: [2026],
			check: { ran: false }
		} as unknown as Savings;
		const f = savingsFigures(a, s);
		expect(f[1]).toEqual({ label: 'Rate', value: 'None' });
	});
});

describe('checkingFigures', () => {
	it('shows Balance alone without Available', () => {
		const f = checkingFigures(account({ balanceCents: 250000 }));
		expect(f).toEqual([{ label: 'Balance', value: '$2,500.00' }]);
	});

	it('adds Available when the bank gives it, and tags a prediction', () => {
		const f = checkingFigures(
			account({ balanceCents: 250000, availableCents: 240000, predicted: true })
		);
		expect(f.map((x) => x.label)).toEqual(['Balance', 'Available']);
		expect(f[0]?.tag).toBe('Estimate');
		expect(f[1]?.value).toBe('$2,400.00');
	});
});

describe('cardFigures', () => {
	const pay = (postedOn: string, amountCents: number, accountName: string) => ({
		postedOn,
		amountCents,
		description: 'CARD PAYMENT',
		accountName,
		automatic: false,
		inBalance: false
	});

	it('shows Owed, Next due with its date, and the last payment', () => {
		const a = account({ kind: 'card', balanceCents: -32010 });
		const f = cardFigures(
			a,
			[due({ handled: true, dueOn: '2026-12-15' }), due({})],
			[
				pay('2026-11-10', 15000, 'Bills Checking'),
				pay('2026-12-10', 20000, 'Everyday'),
				pay('2026-10-10', 9000, 'Everyday')
			]
		);
		expect(f.map((x) => x.label)).toEqual(['Owed', 'Next due', 'Last payment']);
		expect(f.map((x) => x.value)).toEqual(['$320.10', '$45.00', '$200.00']);
		expect(notes(f)).toEqual(['', 'Due Jan 15, 2027', 'Dec 10, 2026, from Everyday']);
	});

	it('shows the last payment in the currency of the card', () => {
		const a = account({ kind: 'card', balanceCents: -32010, currency: 'EUR' });
		const f = cardFigures(a, [], [pay('2026-12-10', 20000, 'Everyday')]);
		expect(f[2]?.value).toBe('200.00 EUR');
	});

	it('says when the next amount due is overdue', () => {
		const a = account({ kind: 'card', balanceCents: -32010 });
		const f = cardFigures(a, [due({ dueOn: '2026-12-20', overdue: true })], []);
		expect(f[1]).toMatchObject({
			value: '$45.00',
			note: 'Overdue since Dec 20, 2026',
			overdue: true
		});
	});

	it('shows Nothing due and None yet when there is nothing', () => {
		const f = cardFigures(account({ kind: 'card', balanceCents: 0 }), [], []);
		expect(f.map((x) => x.value)).toEqual(['$0.00', 'Nothing due', 'None yet']);
		expect(f[2]?.note).toBeUndefined();
	});
});

describe('promotionFigures', () => {
	const plan = {
		accountId: 3,
		name: 'Appliance store 0%',
		endOn: '2027-06-30',
		remainingCents: 90000,
		payoffCents: 60000,
		amountUnknown: false,
		remainingPredicted: false,
		payoffPredicted: false,
		needsPayoff: true,
		payoffPaid: false,
		ended: false,
		warnFrom: '2027-03-30'
	} as components['schemas']['PromoPlan'];
	const a = account({ kind: 'promotion', balanceCents: -90000 });

	it('shows Owed, Ends, Pay each month, without Savings cover when not tracked', () => {
		const f = promotionFigures(a, plan, [due({ kind: 'promotion', amountCents: 5000 })], undefined);
		expect(f.map((x) => x.label)).toEqual(['Owed', 'Ends', 'Pay each month']);
		expect(f.map((x) => x.value)).toEqual(['$900.00', 'Jun 30, 2027', '$50.00']);
	});

	it('adds Savings cover: Covered, or Short by the rest, with the payoff date and the savings', () => {
		const p = {
			covered: true,
			shortCents: 0,
			amountUnknown: false,
			on: '2027-06-01'
		} as CoveragePayoff;
		const one = promotionFigures(a, plan, [], p, ['Rainy Day Savings'])[3];
		expect(one).toMatchObject({
			label: 'Savings cover',
			value: 'Covered',
			note: 'Jun 1, 2027, from Rainy Day Savings'
		});
		expect(one?.help?.length).toBeGreaterThan(0);
		const short = { ...p, covered: false, shortCents: 12000 };
		expect(
			promotionFigures(a, plan, [], short, ['Rainy Day Savings', 'Holiday Fund'])[3]
		).toMatchObject({
			value: 'Short $120.00',
			note: 'Jun 1, 2027, from Rainy Day Savings and Holiday Fund'
		});
		expect(promotionFigures(a, plan, [], short, ['A', 'B', 'C'])[3]?.note).toBe(
			'Jun 1, 2027, from A, B and C'
		);
	});

	it('gives no note when the payoff amount is not known', () => {
		const p = {
			covered: false,
			shortCents: 0,
			amountUnknown: true,
			on: '2027-06-01'
		} as CoveragePayoff;
		expect(promotionFigures(a, plan, [], p, ['Rainy Day Savings'])[3]?.note).toBeUndefined();
	});
});

describe('overviewFigures', () => {
	type Overview = components['schemas']['Overview'];
	const o = {
		cashCents: 668479,
		leftAfterCents: 500000,
		leftAfterPredicted: true,
		financeDaysSet: true,
		due: [],
		accounts: [],
		attention: [],
		criticalDebt: { totalCents: 178905, predicted: false, items: [] },
		longTermDebt: { totalCents: 1724040, predicted: true, items: [] }
	} as unknown as Overview;

	it('shows the balance, what is allocated, what is left, and both debts', () => {
		const f = overviewFigures(o);
		expect(f.map((x) => x.label)).toEqual([
			'Current balance',
			'Allocated on finance day',
			'Balance after allocation',
			'Critical Debt',
			'Long Term Debt'
		]);
		expect(f.map((x) => x.value)).toEqual([
			'$6,684.79',
			'$1,684.79',
			'$5,000.00',
			'-$1,789.05',
			'-$17,240.40'
		]);
		expect(f.map((x) => x.tag)).toEqual([undefined, 'Estimate', 'Estimate', undefined, 'Estimate']);
	});

	it('says Due by date without finance days', () => {
		expect(overviewFigures({ ...o, financeDaysSet: false })[1]?.label).toBe('Due by date');
	});
});

describe('account tabs', () => {
	// Linked payments show in Transactions, so no screen has a Payments tab.
	it('have no Payments tab', () => {
		const ids = (t: { id: string }[]) => t.map((x) => x.id);
		expect(ids(cardTabs(false))).toEqual(['transactions', 'due']);
		expect(ids(cardTabs(true))).toEqual(['transactions', 'due', 'promotions']);
		expect(ids(loanTabs)).toEqual(['transactions', 'due', 'schedule', 'compare']);
		expect(ids(promotionTabs)).toEqual(['transactions', 'due', 'plan']);
	});
});
