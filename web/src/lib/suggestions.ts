// The suggestions screen: links waiting for the person to accept or reject,
// one entry per transaction with its proposed targets, best first. The
// server decides what is suggested; the page groups, names and drops them.

import type { components } from './api/schema';
import { exactDollars } from './expectedMatch.ts';
import { daysBetween } from './promoPlan.ts';

type Suggestion = components['schemas']['Suggestion'];

/** One transaction waiting, with the targets proposed for it. */
export type SuggestionGroup = {
	transactionId: number;
	accountId: number;
	accountName: string;
	postedOn: string;
	amountCents: number;
	description: string;
	targets: Suggestion[];
};

/** Suggestions grouped by transaction, in the order the server gives them. */
export function groupSuggestions(list: Suggestion[]): SuggestionGroup[] {
	const groups: SuggestionGroup[] = [];
	const byId = new Map<number, SuggestionGroup>();
	for (const s of list) {
		let g = byId.get(s.transactionId);
		if (!g) {
			g = {
				transactionId: s.transactionId,
				accountId: s.accountId,
				accountName: s.accountName,
				postedOn: s.postedOn,
				amountCents: s.amountCents,
				description: s.description,
				targets: []
			};
			byId.set(s.transactionId, g);
			groups.push(g);
		}
		g.targets.push(s);
	}
	return groups;
}

/** How many transactions wait for a decision. */
export function transactionCount(list: { transactionId: number }[]): number {
	return new Set(list.map((s) => s.transactionId)).size;
}

/** "1 suggestion", "3 suggestions". */
export function countText(n: number): string {
	return n === 1 ? '1 suggestion' : `${n} suggestions`;
}

/** A prompt's words: "1 suggestion waiting", "No suggestions waiting". */
export function waitingText(n: number): string {
	return `${n === 0 ? 'No suggestions' : countText(n)} waiting`;
}

/** The Overview button: "Review 1 suggestion", "Review 3 suggestions". */
export function reviewText(n: number): string {
	return `Review ${countText(n)}`;
}

/** What a suggestion links the transaction to. */
export function targetText(s: Pick<Suggestion, 'targetKind' | 'targetName'>): string {
	switch (s.targetKind) {
		case 'bill':
			return `Bill: ${s.targetName}`;
		case 'payment':
			return `Payment to ${s.targetName}`;
		case 'transfer':
			return `Transfer with ${s.targetName}`;
		case 'expected':
			return `Expected transaction: ${s.targetName}`;
		case 'pay':
			return `Pay: ${s.targetName}`;
	}
}

/**
 * The suggestions left after one is accepted, as the server would list them:
 * none for that transaction, and none for a target it took. A bill, a
 * transfer's other half and an expected transaction take one link; a card,
 * loan or promotion takes many payments, and pay a deposit for each date.
 */
export function afterAccept(list: Suggestion[], accepted: Suggestion): Suggestion[] {
	const taken = accepted.targetKind !== 'payment' && accepted.targetKind !== 'pay';
	return list.filter(
		(s) =>
			s.transactionId !== accepted.transactionId &&
			!(taken && s.targetKind === accepted.targetKind && s.targetId === accepted.targetId)
	);
}

/** The suggestions left after one is rejected. */
export function afterReject(list: Suggestion[], rejected: Suggestion): Suggestion[] {
	return list.filter((s) => s.id !== rejected.id);
}

/**
 * The auto-confirm switch an accepted suggestion counts toward: a bill's
 * recurring bill, or the card, loan or promotion paid. A one-off bill, a
 * transfer and an expected transaction have none.
 */
export function autoConfirmKey(
	s: Pick<Suggestion, 'targetKind' | 'targetId'>,
	recurringBillId?: number
): { kind: 'recurring' | 'account'; id: number } | null {
	if (s.targetKind === 'bill') {
		return recurringBillId != null ? { kind: 'recurring', id: recurringBillId } : null;
	}
	if (s.targetKind === 'payment') return { kind: 'account', id: s.targetId };
	return null;
}

/**
 * Whether an auto-confirm switch shows on the account or bill screen: when
 * it is on, so it can be turned off, or when it is offered, also after Not
 * now.
 */
export function autoConfirmShown(sw: { on: boolean; offered: boolean; streak?: number }): boolean {
	return sw.on || sw.offered;
}

/**
 * The question a suggestion asks about its transaction: "Is this your City
 * Electric bill?", "Is this a payment to Rewards Card?", "Is this a transfer
 * to Rainy Day?", "Is this the expected Gym membership?".
 */
export function questionText(s: Pick<Suggestion, 'targetKind' | 'targetName'>): string {
	const q = questionParts(s);
	return q.before + q.name + q.after;
}

/** The words around the target's name, so the page can set the name apart. */
const questionAround: Record<Suggestion['targetKind'], [string, string]> = {
	bill: ['Is this your ', ' bill?'],
	payment: ['Is this a payment to ', '?'],
	transfer: ['Is this a transfer to ', '?'],
	expected: ['Is this the expected ', '?'],
	pay: ['Is this your pay, ', '?']
};

/**
 * The question in three parts: the words before the target's name, the name,
 * and the words after it. The page colors the name, so a name that reads like
 * part of a sentence still stands out.
 */
export function questionParts(s: Pick<Suggestion, 'targetKind' | 'targetName'>): {
	before: string;
	name: string;
	after: string;
} {
	const [before, after] = questionAround[s.targetKind];
	return { before, name: s.targetName, after };
}

/** What the transaction's amount is compared with, by target kind. */
const comparedWith: Record<Suggestion['targetKind'], string> = {
	bill: 'the bill',
	payment: 'the amount due',
	transfer: 'the money in',
	expected: 'the expected amount',
	pay: 'the expected pay'
};

/**
 * How far apart a transaction and its target are, in amount and in days:
 * "Same amount, 1 day apart", "$35.80 less than the amount due, 9 days
 * apart", "$12.00 more than the bill, same day". The transaction's amount,
 * without its sign, is compared with the target's amount; for a bill that is
 * the bill's total. A partly paid amount due is compared by the part still
 * unpaid: "... than what is left to pay". Null when the target has no date
 * or amount, such as a payment with no amount due left.
 */
export function differenceText(
	s: Pick<
		Suggestion,
		'targetKind' | 'amountCents' | 'postedOn' | 'targetOn' | 'targetAmountCents' | 'paidCents'
	>
): string | null {
	if (s.targetOn == null || s.targetAmountCents == null) return null;
	const paid = s.targetKind === 'payment' ? (s.paidCents ?? 0) : 0;
	const what = paid > 0 ? 'what is left to pay' : comparedWith[s.targetKind];
	const diff = Math.abs(s.amountCents) - (s.targetAmountCents - paid);
	const amount =
		diff === 0 ? 'Same amount' : `${exactDollars(diff)} ${diff < 0 ? 'less' : 'more'} than ${what}`;
	const n = Math.abs(daysBetween(s.postedOn, s.targetOn));
	const days = n === 0 ? 'same day' : n === 1 ? '1 day apart' : `${n} days apart`;
	return `${amount}, ${days}`;
}
