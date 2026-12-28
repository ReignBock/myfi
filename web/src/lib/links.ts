// Linking a transaction manually: which rows may be linked and to what, and the
// choices the picker offers. The server checks every rule again and its refusal
// is what the person reads.

import type { components } from './api/schema';
import { repeatLine, statusWords, type BillDue, type BillSummary } from './bills.ts';
import { formatDate } from './dates.svelte.ts';
import { formatMoney } from './overview.ts';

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

/** What the picker can link a row to. */
export type LinkKind = 'bill' | 'payment' | 'transfer';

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
 * The links a row can make. Only money out pays a bill or a card; money in can
 * only be the other half of a transfer.
 */
export function linkKinds(amountCents: number): LinkKind[] {
	return amountCents < 0 ? ['bill', 'payment', 'transfer'] : ['transfer'];
}

/** Whether a row gets Make a bill: money out that may be linked. */
export function canMakeBill(t: Omit<Row, 'id' | 'postedOn'>, editable: boolean): boolean {
	return t.amountCents < 0 && canLink(t, editable);
}

/** The private bill that a row pays, for Split this bill, or null. */
export function billToSplit(
	links: Pick<LinkSummary, 'kind' | 'billId' | 'groupId'>[],
	editable: boolean,
	groups: number,
	currency: string
): number | null {
	if (!editable || groups === 0 || currency !== 'USD') return null;
	return links.find((l) => l.kind === 'expected' && l.groupId == null)?.billId ?? null;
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

/**
 * The bills a transaction of ownerId's account can pay: entered ones in its
 * currency that the person can change, or that a group with the owner splits.
 * Those with something left to pay come first, then by name.
 */
export function linkBills(
	bills: BillSummary[],
	groups: { id: number; members: { id: number }[] }[],
	ownerId: number,
	currency: string
): BillSummary[] {
	const shared = new Set(linkGroups(groups, ownerId).map((g) => g.id));
	return bills
		.filter((b) => b.kind === 'bill' && !b.nameHidden && b.currency === currency)
		.filter((b) => (b.split ? shared.has(b.split.groupId) : b.can.change))
		.sort(
			(a, b) => Number(!a.next) - Number(!b.next) || a.name.localeCompare(b.name) || b.id - a.id
		);
}

/** A bill as the picker lists it: its name, and when it is due where others share the name. */
export function billChoiceText(b: BillSummary, bills: BillSummary[]): string {
	if (!bills.some((x) => x.id !== b.id && x.name === b.name)) return b.name;
	const line = b.repeat === 'never' ? null : repeatLine(b);
	const when = line
		? line.charAt(0).toLowerCase() + line.slice(1)
		: b.firstOn && formatDate(b.firstOn);
	return when ? `${b.name}, ${when}` : b.name;
}

/**
 * The bill to start with: of those with something left to pay, else of all, the
 * one whose expected amount is nearest to what t spent.
 */
export function nearestBill(t: { amountCents: number }, bills: BillSummary[]): BillSummary | null {
	const off = (b: BillSummary) =>
		Math.abs((b.next?.expectedCents ?? b.expectedCents ?? 0) + t.amountCents);
	const open = bills.filter((b) => b.next);
	return (open.length > 0 ? open : bills).reduce<BillSummary | null>(
		(x, b) => (x && off(x) <= off(b) ? x : b),
		null
	);
}

/** The due dates that can still take a payment, newest first. */
export function linkDues(dues: BillDue[]): BillDue[] {
	return dues.filter((d) => !d.settled).reverse();
}

/** The due date to start with: the unpaid one nearest to the transaction, else the nearest. */
export function nearestDue(t: { postedOn: string }, dues: BillDue[]): BillDue | null {
	const open = dues.filter((d) => d.status === 'notPaid' || d.status === 'overdue');
	const off = (d: BillDue) => Math.abs(day(d.dueOn) - day(t.postedOn));
	return (open.length > 0 ? open : dues).reduce<BillDue | null>(
		(x, d) => (x && off(x) <= off(d) ? x : d),
		null
	);
}

/** A due date as the picker lists it: "Dec 21, 2026, expected $138.40, overdue". */
export function dueChoiceText(d: BillDue): string {
	const amount =
		d.actualCents != null
			? formatMoney(d.actualCents, d.currency)
			: d.expectedCents != null
				? `expected ${formatMoney(d.expectedCents, d.currency)}`
				: null;
	return [formatDate(d.dueOn), amount, statusWords[d.status].toLowerCase()]
		.filter(Boolean)
		.join(', ');
}
