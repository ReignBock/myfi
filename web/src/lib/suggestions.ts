// The suggestions screen: links waiting for the person to accept or reject,
// one entry per transaction with its proposed targets, best first. The
// server decides what is suggested; the page groups, names and drops them.

import type { components } from './api/schema';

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
	}
}

/**
 * The suggestions left after one is accepted, as the server would list them:
 * none for that transaction, and none for a target it took. A bill, a
 * transfer's other half and an expected transaction take one link; a card,
 * loan or promotion takes many payments.
 */
export function afterAccept(list: Suggestion[], accepted: Suggestion): Suggestion[] {
	const taken = accepted.targetKind !== 'payment';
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
