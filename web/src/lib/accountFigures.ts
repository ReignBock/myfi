// The key figures at the top of an account screen (the page system design,
// 5.4): a label, one value, at most one short note, and a tag when the value
// is predicted or estimated.
import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';
import { exactDollars } from './expectedMatch.ts';
import { formatBp, formatCents } from './money.ts';
import { monthShort } from './months.ts';

type Loan = components['schemas']['Loan'];
type Details = components['schemas']['AccountDetails'];

export type FigureData = {
	label: string;
	value: string;
	tag?: 'Predicted' | 'Estimate';
	note?: string;
};

/** "2029-07-05" becomes "Jul 2029". */
function monthYear(d: string): string {
	return `${monthShort(d.slice(0, 7))} ${d.slice(0, 4)}`;
}

function plural(n: number, one: string, many: string): string {
	return `${n} ${n === 1 ? one : many}`;
}

/**
 * A loan's figures: Owed, Next payment, Rate, Paid off and Interest to come.
 * A balance owed is negative; Owed shows it as a positive amount.
 */
export function loanFigures(loan: Loan, details: Details): FigureData[] {
	const coming = loan.payments.filter((p) => p.future);
	const next = coming[0];
	const owed: FigureData = { label: 'Owed', value: formatCents(-loan.balanceCents) };
	if (loan.balancePredicted) owed.tag = 'Predicted';
	if (details.originalCents != null)
		owed.note = `of ${exactDollars(details.originalCents)} borrowed`;

	const payment: FigureData = { label: 'Next payment', value: formatCents(loan.paymentCents) };
	if (next) payment.note = `Due ${formatDate(next.on)}`;

	const rate: FigureData = { label: 'Rate', value: formatBp(loan.rateBp) };
	if (details.termMonths != null) rate.note = plural(details.termMonths, 'month', 'months');

	let end: FigureData;
	if (loan.neverPaid) {
		end = { label: 'Paid off', value: 'Never', note: 'at this payment' };
	} else {
		end = { label: 'Paid off', value: loan.endOn ? monthYear(loan.endOn) : 'Unknown' };
		if (loan.endOn && loan.endOnEstimated) end.tag = 'Estimate';
		if (coming.length > 0) end.note = `${plural(coming.length, 'payment', 'payments')} left`;
	}

	const interest: FigureData = {
		label: 'Interest',
		value: formatCents(loan.interestToComeCents),
		note: `${exactDollars(loan.interestPaidCents)} paid`
	};
	return [owed, payment, rate, end, interest];
}

/** A loan screen's tabs, in order; the first is the default. */
export const loanTabs = [
	{ id: 'transactions', label: 'Transactions' },
	{ id: 'due', label: 'Amounts due' },
	{ id: 'payments', label: 'Payments' },
	{ id: 'schedule', label: 'Schedule' },
	{ id: 'compare', label: 'Pay faster or save' }
];
