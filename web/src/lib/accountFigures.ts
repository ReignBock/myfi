// The key figures at the top of an account screen: a label, one value, at
// most one short note, and a tag when the value is an estimate.
import type { HelpPart } from './account.ts';
import type { components } from './api/schema';
import { dueWhen } from './promoPlan.ts';
import { formatDate } from './dates.svelte.ts';
import { exactMoney } from './expectedMatch.ts';
import {
	afterAllocationHelp,
	allocatedHelp,
	availableHelp,
	criticalDebtHelp,
	longTermDebtHelp
} from './help.ts';
import { overdueText } from './overview.ts';
import { formatBp } from './money.ts';
import { formatApy } from './savings.ts';
import { monthShort } from './months.ts';

type Loan = components['schemas']['Loan'];
type Details = components['schemas']['AccountDetails'];
type PaymentLink = components['schemas']['PaymentLink'];

export type FigureData = {
	label: string;
	value: string;
	tag?: 'Estimate' | 'Expected';
	note?: string;
	/** The value is overdue: it gets the red "!" before it. */
	overdue?: boolean;
	/** What the figure means, in a "?" beside its label. */
	help?: HelpPart[];
};

/**
 * A figure's amount, always with cents so figures side by side read alike:
 * "$45.00", "-$12.50", or "1,234.56 EUR" in another currency.
 */
export function money(c: number, currency = 'USD'): string {
	return (c < 0 ? '-' : '') + exactMoney(c, currency);
}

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
export function loanFigures(loan: Loan, details: Details, currency: string): FigureData[] {
	const coming = loan.payments.filter((p) => p.future);
	const next = coming[0];
	const owed: FigureData = { label: 'Owed', value: money(-loan.balanceCents, currency) };
	if (loan.balancePredicted) owed.tag = 'Estimate';
	if (details.originalCents != null)
		owed.note = `of ${exactMoney(details.originalCents, currency)} borrowed`;

	const payment: FigureData = { label: 'Next payment', value: money(loan.paymentCents, currency) };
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
		value: money(loan.interestToComeCents, currency),
		note: `${exactMoney(loan.interestPaidCents, currency)} paid`
	};
	return [owed, payment, rate, end, interest];
}

/** A loan screen's tabs, in order; the first is the default. */
export const loanTabs = [
	{ id: 'transactions', label: 'Transactions' },
	{ id: 'due', label: 'Amounts due' },
	{ id: 'schedule', label: 'Schedule' },
	{ id: 'compare', label: 'Pay faster or save' }
];

type Account = components['schemas']['Account'];
type Savings = components['schemas']['Savings'];
type Due = components['schemas']['Due'];
type PromoPlan = components['schemas']['PromoPlan'];
type CoveragePayoff = components['schemas']['CoveragePayoff'];

function balance(a: Account, label: string, cents: number): FigureData {
	const f: FigureData = { label, value: money(cents, a.currency) };
	if (a.predicted) f.tag = 'Estimate';
	return f;
}

/**
 * The next regular amount due: the first one not handled and not a payoff,
 * and not a finance day's extra payment that is already made.
 */
function nextDue(due: Due[]): Due | undefined {
	return due.find((d) => !d.handled && !d.payoff && !(d.onFinanceDay && d.covered));
}

/** Checking: Balance, and Available when the bank gives it. */
export function checkingFigures(a: Account): FigureData[] {
	const f = [balance(a, 'Balance', a.balanceCents)];
	if (a.availableCents != null)
		f.push({
			label: 'Available',
			value: money(a.availableCents, a.currency),
			help: availableHelp
		});
	return f;
}

/**
 * Savings: Balance (Available as its note), the Rate with the day it
 * started, and the interest earned in the year shown.
 */
export function savingsFigures(a: Account, s: Savings): FigureData[] {
	const bal = balance(a, 'Balance', a.balanceCents);
	if (a.availableCents != null) bal.note = `Available ${money(a.availableCents, a.currency)}`;
	const rate: FigureData = s.current
		? {
				label: 'Rate',
				value: `${formatApy(s.current.rateBp)} APY`,
				note: `Since ${formatDate(s.current.fromOn)}`
			}
		: { label: 'Rate', value: 'None' };
	return [
		bal,
		rate,
		{ label: `Interest in ${s.year}`, value: money(s.yearTotalCents, a.currency) }
	];
}

/**
 * A card: Owed, the next amount due with its date (or since when it is
 * overdue), and the last payment linked to it, with its day and account.
 */
export function cardFigures(a: Account, due: Due[], payments: PaymentLink[]): FigureData[] {
	const next = nextDue(due);
	const nextFig: FigureData = next
		? {
				label: 'Next due',
				value: money(next.amountCents, a.currency),
				note: next.overdue ? overdueText(next.overdueSince ?? next.dueOn) : dueWhen(next),
				overdue: next.overdue || undefined
			}
		: { label: 'Next due', value: 'Nothing due' };
	if (next?.predicted) nextFig.tag = 'Estimate';
	const last = payments.reduce<PaymentLink | undefined>(
		(l, p) => (!l || p.postedOn > l.postedOn ? p : l),
		undefined
	);
	const lastFig: FigureData = last
		? {
				label: 'Last payment',
				value: money(last.amountCents, a.currency),
				note: `${formatDate(last.postedOn)}, from ${last.accountName}`
			}
		: { label: 'Last payment', value: 'None yet' };
	return [balance(a, 'Owed', -a.balanceCents), nextFig, lastFig];
}

/**
 * A 0% promotion: Owed, the day the promotion ends, the regular payment,
 * and whether savings cover its payoff when savings are tracked.
 */
export function promotionFigures(
	a: Account,
	plan: PromoPlan | undefined,
	due: Due[],
	cover: CoveragePayoff | undefined,
	savings: string[] = []
): FigureData[] {
	const next = nextDue(due);
	const f: FigureData[] = [
		balance(a, 'Owed', -a.balanceCents),
		{ label: 'Ends', value: plan ? formatDate(plan.endOn) : 'Not set' },
		next
			? { label: 'Pay each month', value: money(next.amountCents, a.currency) }
			: { label: 'Pay each month', value: 'Nothing due' }
	];
	if (cover)
		f.push({
			label: 'Savings cover',
			value: cover.amountUnknown
				? 'Unknown'
				: cover.covered
					? 'Covered'
					: `Short ${money(cover.shortCents)}`,
			...(cover.amountUnknown || savings.length === 0
				? {}
				: { note: `${formatDate(cover.on)}, from ${namesText(savings)}` }),
			help: [
				{
					text: 'Your savings accounts added together, set against each 0% payoff in date order. An earlier payoff takes from the savings first, so a later one can be short.'
				}
			]
		});
	return f;
}

/** Names joined for a sentence: "A", "A and B", "A, B and C". */
function namesText(names: string[]): string {
	if (names.length <= 1) return names[0] ?? '';
	return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

/** A card's tabs; Promotions shows only when it carries 0% promotions. */
export function cardTabs(promotions: boolean) {
	const t = [
		{ id: 'transactions', label: 'Transactions' },
		{ id: 'due', label: 'Amounts due' }
	];
	if (promotions) t.push({ id: 'promotions', label: 'Promotions' });
	return t;
}

/** A 0% promotion's tabs. */
export const promotionTabs = [
	{ id: 'transactions', label: 'Transactions' },
	{ id: 'due', label: 'Amounts due' },
	{ id: 'plan', label: 'Payoff plan' }
];

type Overview = components['schemas']['Overview'];

/**
 * Overview's figures: the current balance, what is allocated on finance day
 * (the balance less what is left after it), what is left, and both debt
 * totals, negative as owed. Without finance days the second reads Due by date.
 */
export function overviewFigures(o: Overview): FigureData[] {
	const tag = (p: boolean): Pick<FigureData, 'tag'> => (p ? { tag: 'Estimate' } : {});
	return [
		{ label: 'Current balance', value: money(o.cashCents) },
		{
			label: o.financeDaysSet ? 'Allocated on finance day' : 'Due by date',
			value: money(o.cashCents - o.leftAfterCents),
			help: allocatedHelp(o.financeDaysSet),
			...tag(o.leftAfterPredicted)
		},
		{
			label: 'Balance after allocation',
			value: money(o.leftAfterCents),
			help: afterAllocationHelp(o.cashCents, o.leftAfterCents),
			...tag(o.leftAfterPredicted)
		},
		{
			label: 'Critical Debt',
			value: money(-o.criticalDebt.totalCents),
			help: criticalDebtHelp,
			...tag(o.criticalDebt.predicted)
		},
		{
			label: 'Long Term Debt',
			value: money(-o.longTermDebt.totalCents),
			help: longTermDebtHelp,
			...tag(o.longTermDebt.predicted)
		}
	];
}
