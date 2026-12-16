// A transaction matched to an expected transaction: the words for its two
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

/** The actual amount, with the bank's sign. */
function actualCents(m: ExpectedMatch): number {
	return m.expectedCents + m.differenceCents;
}

/**
 * How far the actual amount is from the expected one, by size: "$84.00
 * more" or "$12.00 less". Empty for a paid match and for no difference.
 */
export function differenceText(m: ExpectedMatch): string {
	if (m.state === 'paid' || m.differenceCents === 0) return '';
	const more = Math.abs(actualCents(m)) > Math.abs(m.expectedCents);
	return `${exactDollars(m.differenceCents)} ${more ? 'more' : 'less'}`;
}

/** Both amounts and the difference: "Paid $1,284.00, expected $1,200.00, $84.00 more". */
export function matchText(m: ExpectedMatch): string {
	const actual = actualCents(m);
	const verb = actual > 0 ? 'Received' : 'Paid';
	const parts = [`${verb} ${exactDollars(actual)}`, `expected ${exactDollars(m.expectedCents)}`];
	const diff = differenceText(m);
	if (diff) parts.push(diff);
	return parts.join(', ');
}

/** The offer to change a repeating expected amount. Empty for a one-off one. */
export function amountQuestion(m: ExpectedMatch): string {
	if (m.repeat === 'none') return '';
	const next = m.repeat === 'monthly' ? "next month's" : "next year's";
	return `Change ${next} expected amount to ${exactDollars(actualCents(m))}?`;
}

/** The Change button: "Change to $1,284.00". */
export function changeLabel(m: ExpectedMatch): string {
	return `Change to ${exactDollars(actualCents(m))}`;
}

/** The Keep button: "Keep $1,200.00". */
export function keepLabel(m: ExpectedMatch): string {
	return `Keep ${exactDollars(m.expectedCents)}`;
}

/**
 * The note as the API takes it: the trimmed text, null to remove the note
 * there was, or undefined to leave it as it is.
 */
export function noteBody(typed: string, current: string | undefined): string | null | undefined {
	const t = typed.trim();
	if (t === (current ?? '')) return undefined;
	return t === '' ? null : t;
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
