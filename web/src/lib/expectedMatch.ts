// A transaction matched to a bill or an expected transaction: the words for its two
// amounts, the difference, and the offer to change a repeating expected
// amount. Display only: the server decides the state, and money stays in
// integer cents with the bank's sign until it is shown.

import type { components } from './api/schema';

type ExpectedMatch = components['schemas']['ExpectedMatch'];

/** Where a match shows: the account screen or step 3 of the finance day. */
export type MatchPlace = 'account' | 'step';

function group(digits: string): string {
	return digits.replace(/\B(?=(\d{3})+$)/g, ',');
}

/** A size of money with its cents always shown: -128400 becomes "$1,284.00". */
export function exactDollars(c: number): string {
	const abs = Math.abs(c);
	return `$${group(String(Math.floor(abs / 100)))}.${String(abs % 100).padStart(2, '0')}`;
}

/** The same in a currency: "$1,284.00", or "1,284.00 EUR". */
export function exactMoney(c: number, currency: string): string {
	const s = exactDollars(c);
	return currency === 'USD' ? s : `${s.replace('$', '')} ${currency}`;
}

/** The actual amount, with the bank's sign. */
function actualCents(m: ExpectedMatch): number {
	return m.expectedCents + m.differenceCents;
}

/**
 * How far the actual amount is from the expected one, by size: "$84.00
 * more than expected" or "$12.00 less than expected". A paid match, or one
 * with no difference, reads "Paid as expected" ("Received" for money in).
 */
export function differenceText(m: ExpectedMatch, currency = 'USD'): string {
	if (m.state === 'paid' || m.differenceCents === 0) return `${actualTerm(m)} as expected`;
	const more = Math.abs(actualCents(m)) > Math.abs(m.expectedCents);
	return `${exactMoney(m.differenceCents, currency)} ${more ? 'more' : 'less'} than expected`;
}

/** "Paid" for money out, "Received" for money in. */
function actualTerm(m: ExpectedMatch): 'Paid' | 'Received' {
	return actualCents(m) > 0 ? 'Received' : 'Paid';
}

/** One line of a match's figures: a term and its value. */
type MatchFigure = { term: string; value: string };

/** The expected amount, the actual amount, and the difference, in that order. */
export function matchFigures(m: ExpectedMatch, currency = 'USD'): MatchFigure[] {
	return [
		{ term: 'Expected', value: exactMoney(m.expectedCents, currency) },
		{ term: actualTerm(m), value: exactMoney(actualCents(m), currency) },
		{ term: 'Difference', value: differenceText(m, currency) }
	];
}

/**
 * What a match asks of a person with edit rights: the amount for its
 * repeating bill or expected transaction (which also records Got it), Got it alone
 * when there is no amount to choose, or nothing.
 */
export function answerFor(m: ExpectedMatch, editable: boolean): 'amount' | 'gotIt' | null {
	if (!editable) return null;
	if (m.amountOffer && (m.state === 'different' || m.state === 'offer')) return 'amount';
	if (m.state === 'different') return 'gotIt';
	return null;
}

/** Whose amount the answer sets: "Next year's Car insurance". */
export function offerLead(m: ExpectedMatch): string {
	return `${m.repeat === 'monthly' ? 'Next month' : 'Next year'}'s ${m.description}`;
}

/** The answer that uses the actual amount: "Expect $1,284.00". */
export function expectLabel(m: ExpectedMatch, currency = 'USD'): string {
	return `Expect ${exactMoney(actualCents(m), currency)}`;
}

/** The answer that leaves the amount: "Keep $1,200.00". */
export function keepLabel(m: ExpectedMatch, currency = 'USD'): string {
	return `Keep ${exactMoney(m.expectedCents, currency)}`;
}

/**
 * Whether Undo link shows. It needs edit rights and a match the server can
 * undo (an older match of a repeating expected transaction cannot). The
 * account screen then always offers it; step 3 only while the difference
 * waits for Got it.
 */
export function showsUndo(m: ExpectedMatch, place: MatchPlace, editable: boolean): boolean {
	if (!editable || !m.undoable) return false;
	return place === 'account' || m.state === 'different';
}
