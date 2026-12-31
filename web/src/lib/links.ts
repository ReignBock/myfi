// Linking a transaction manually: which rows may be linked and to what, and the
// choices the picker offers. The server checks every rule again and its refusal
// is what the person reads.

import type { components } from './api/schema';
import { repeatLine, statusWords, type BillDue, type BillSummary } from './bills.ts';
import { formatDate } from './dates.svelte.ts';
import { formatMoney } from './overview.ts';

type EntryToLink = components['schemas']['EntryToLink'];
type LinkSummary = components['schemas']['LinkSummary'];
type Suggestion = components['schemas']['Suggestion'];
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
export type LinkKind = 'expected' | 'bill' | 'payment' | 'transfer';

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
 * only be the other half of a transfer. When the transaction can be the other side of
 * one added manually on another account, that comes first: the money then counts once.
 */
export function linkKinds(amountCents: number, otherSides = false): LinkKind[] {
	const kinds: LinkKind[] = amountCents < 0 ? ['bill', 'payment', 'transfer'] : ['transfer'];
	return otherSides ? ['expected', ...kinds] : kinds;
}

type OtherSide = Pick<Suggestion, 'targetName' | 'targetOn' | 'targetAmountCents'>;

/** An expected other side as the picker lists it: "To the lender, Dec 9, 2026, $925". */
export function otherSideText(s: OtherSide, currency: string): string {
	const amount = s.targetAmountCents != null && formatMoney(s.targetAmountCents, currency);
	return [s.targetName, s.targetOn && formatDate(s.targetOn), amount].filter(Boolean).join(', ');
}

/** Whether a row gets Make a bill: money out that may be linked. */
export function canMakeBill(t: Omit<Row, 'id' | 'postedOn'>, editable: boolean): boolean {
	return t.amountCents < 0 && canLink(t, editable);
}

/** The bill that a row pays and no group splits yet, for Split this bill, or null. */
export function billToSplit(links: Pick<LinkSummary, 'billId' | 'canSplit'>[]): number | null {
	return links.find((l) => l.canSplit)?.billId ?? null;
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
 * Rows of another account that can be the other half of t's transfer: money the
 * other way, posted at most 3 days apart, in no transfer or bill. It is the same
 * amount when both accounts are in one currency.
 */
export function transferMatches<R extends Row>(t: Row, rows: R[], oneCurrency: boolean): R[] {
	return rows.filter(
		(r) =>
			(oneCurrency ? r.amountCents === -t.amountCents : r.amountCents * t.amountCents < 0) &&
			!r.pending &&
			r.source !== 'expected' &&
			Math.abs(day(r.postedOn) - day(t.postedOn)) <= transferDays * 86_400_000 &&
			!r.links.some((l) => l.kind === 'transfer' || l.kind === 'bill' || l.kind === 'split')
	);
}

/**
 * The bills a transaction of ownerId's account can pay: entered ones that have a
 * due date in its currency to pay, and that the person can change or a group with
 * the owner splits. A due date keeps its currency when the bill gets another.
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
		.filter((b) => b.kind === 'bill' && !b.nameHidden)
		.filter((b) => b.dueCurrencies.includes(currency))
		.filter((b) => (b.split ? shared.has(b.split.groupId) : b.can.change))
		.sort(
			(a, b) => Number(!a.next) - Number(!b.next) || a.name.localeCompare(b.name) || b.id - a.id
		);
}

/** When a bill is due, where others share its name, or null. */
export function billWhen(b: BillSummary, bills: BillSummary[]): string | null {
	if (!bills.some((x) => x.id !== b.id && x.name === b.name)) return null;
	const line = b.repeat === 'never' ? null : repeatLine(b);
	return line ?? (b.firstOn ? formatDate(b.firstOn) : null);
}

/** A bill as the picker lists it: its name, and when it is due where others share the name. */
export function billChoiceText(b: BillSummary, bills: BillSummary[]): string {
	const line = billWhen(b, bills);
	const repeats = b.repeat && b.repeat !== 'never';
	const when = line && repeats ? line.charAt(0).toLowerCase() + line.slice(1) : line;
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

/** The due dates that can still take a payment in currency, newest first. */
export function linkDues(dues: BillDue[], currency: string): BillDue[] {
	return dues.filter((d) => !d.settled && !d.paymentNumber && d.currency === currency).reverse();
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

/** A due date's amount and status: "Expected $138.40, overdue". */
export function dueStands(d: BillDue): string {
	const word = statusWords[d.status];
	if (d.actualCents != null)
		return `${formatMoney(d.actualCents, d.currency)}, ${word.toLowerCase()}`;
	if (d.expectedCents == null) return word;
	return `Expected ${formatMoney(d.expectedCents, d.currency)}, ${word.toLowerCase()}`;
}

/** A due date as the picker lists it: "Dec 21, 2026, expected $138.40, overdue". */
export function dueChoiceText(d: BillDue): string {
	const stands = dueStands(d);
	return `${formatDate(d.dueOn)}, ${stands.charAt(0).toLowerCase()}${stands.slice(1)}`;
}

type Entry = Pick<EntryToLink, 'name' | 'groupName' | 'date' | 'expectedCents'>;

/** The group, day and amount of an entry of a split that ended. */
export function entryWhen(e: Entry): string {
	const amount = e.expectedCents != null && `expected ${formatMoney(e.expectedCents, 'USD')}`;
	return [e.groupName, formatDate(e.date), amount].filter(Boolean).join(', ');
}

/** Such an entry as the picker lists it: "Power, Home, Dec 5, 2026, expected $120". */
export function entryChoiceText(e: Entry): string {
	return `${e.name}, ${entryWhen(e)}`;
}
