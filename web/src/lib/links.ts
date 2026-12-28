// Linking a transaction manually: which rows may be linked and to what, the
// choices the picker offers, and the form that splits a transaction. The
// server checks every rule again and its refusal is what the person reads.

import type { components } from './api/schema';
import {
	activeTypes,
	centsToInput,
	maxPayee,
	splitChanged,
	toInput,
	typePortions,
	type FormState
} from './billForm.ts';
import { formatCents } from './money.ts';
import { formatDate } from './dates.svelte.ts';

type BillType = components['schemas']['BillType'];
type BillLink = components['schemas']['BillLink'];
type Portion = components['schemas']['Portion'];
type BillFromTransactionInput = components['schemas']['BillFromTransactionInput'];
type LinkSummary = components['schemas']['LinkSummary'];
type Source = components['schemas']['Transaction']['source'];

type Row = {
	id: number;
	amountCents: number;
	postedOn: string;
	source: Source;
	pending: boolean;
	links: Pick<LinkSummary, 'kind'>[];
};

/** What the picker can link a row to. newBill makes a shared bill from it. */
export type LinkKind = 'bill' | 'newBill' | 'payment' | 'transfer';

/**
 * Whether a row gets Link: edit rights on its account, posted, not
 * expected, and not linked yet. Pending and expected rows are never linked.
 */
export function canLink(
	t: Omit<Row, 'id' | 'amountCents' | 'postedOn'>,
	editable: boolean
): boolean {
	return editable && !t.pending && t.source !== 'expected' && t.links.length === 0;
}

/**
 * The links a row of an account in currency can make. Only money out pays a bill
 * or a card, and only US dollars a shared bill; money in can only be the other
 * half of a transfer.
 */
export function linkKinds(amountCents: number, currency: string): LinkKind[] {
	if (amountCents >= 0) return ['transfer'];
	return currency === 'USD' ? ['bill', 'newBill', 'payment', 'transfer'] : ['payment', 'transfer'];
}

/**
 * Whether a row gets the Split this transaction button: money out that may be
 * linked, in US dollars, when the person shares a split group with the account's
 * owner.
 */
export function canSplit(
	t: Omit<Row, 'id' | 'postedOn'>,
	editable: boolean,
	groups: number,
	currency: string
): boolean {
	return groups > 0 && currency === 'USD' && t.amountCents < 0 && canLink(t, editable);
}

/** The person's groups that the account's owner is in: a bill there may take the row. */
export function linkGroups<G extends { members: { id: number }[] }>(
	groups: G[],
	ownerId: number
): G[] {
	return groups.filter((g) => g.members.some((m) => m.id === ownerId));
}

function day(d: string): number {
	return Date.UTC(Number(d.slice(0, 4)), Number(d.slice(5, 7)) - 1, Number(d.slice(8, 10)));
}

/** The most days apart the two halves of a transfer may be. */
export const transferDays = 3;

/** The first day the other half of a transfer posted on d may have posted. */
export function transferSince(d: string): string {
	return new Date(day(d) - transferDays * 86_400_000).toISOString().slice(0, 10);
}

/**
 * Rows of another account that can be the other half of t's transfer: the
 * opposite amount, posted at most 3 days apart, in no transfer or bill.
 */
export function transferMatches<R extends Row>(t: Row, rows: R[]): R[] {
	return rows.filter(
		(r) =>
			r.amountCents === -t.amountCents &&
			!r.pending &&
			r.source !== 'expected' &&
			Math.abs(day(r.postedOn) - day(t.postedOn)) <= transferDays * 86_400_000 &&
			!r.links.some((l) => l.kind === 'transfer' || l.kind === 'bill')
	);
}

/** A bill as the picker lists it: payee, date, and its amount when known. */
export function billChoiceText(b: {
	payee: string;
	date: string;
	actualCents?: number;
	expectedCents?: number;
}): string {
	const parts = [b.payee, formatDate(b.date)];
	if (b.actualCents != null) parts.push(formatCents(b.actualCents));
	else if (b.expectedCents != null) parts.push(`expected ${formatCents(b.expectedCents)}`);
	return parts.join(', ');
}

/**
 * The form for the split of a transaction alone: what it spent as the
 * amount, its date, its description as the payee, and the account's owner
 * as the payer.
 */
export function billFormFromTransaction(
	t: { amountCents: number; postedOn: string; description: string },
	group: { members: { id: number }[] },
	types: BillType[],
	ownerId: number,
	today: string
): FormState {
	const type = activeTypes(types)[0];
	const payer = group.members.find((m) => m.id === ownerId) ?? group.members[0];
	return {
		amount: centsToInput(Math.abs(t.amountCents)),
		payee: [...t.description.trim()].slice(0, maxPayee).join(''),
		billTypeId: type?.id ?? null,
		payerId: payer?.id ?? null,
		date: t.postedOn,
		comment: '',
		overrideSplit: false,
		portions: typePortions(type, group.members),
		today
	};
}

/** The request that makes the bill: the transaction sets its amount. */
export function billFromTransactionInput(
	f: FormState,
	types: BillType[],
	groupId: number
): BillFromTransactionInput {
	const body = toInput(f, types);
	delete body.actualCents;
	return { groupId, ...body };
}

/**
 * What goes with the split of one transaction when that is unlinked, besides
 * the split itself: "its comment and its own percentages". Null when it has
 * neither, so nothing typed is lost.
 */
export function splitLoss(
	entry: { comment: string; portions: Portion[] },
	type: BillType | undefined
): string | null {
	const lost = [
		entry.comment !== '' && 'its comment',
		splitChanged(entry.portions, type) && 'its own percentages'
	].filter(Boolean);
	return lost.length > 0 ? lost.join(' and ') : null;
}

/**
 * The control a bill's linked transaction gets: Undo for an automatic link,
 * Unlink for another, and none for people who cannot edit its account (the
 * server gives them no transaction ID).
 */
export function billLinkControl(
	l: Pick<BillLink, 'automatic' | 'transactionId'>
): 'Undo' | 'Unlink' | null {
	if (l.transactionId == null) return null;
	return l.automatic ? 'Undo' : 'Unlink';
}
