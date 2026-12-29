// The account screen: who may change what, how rows and amounts read, and
// the forms for entries, balances and details. The server does every sum and
// keeps the bank's sign (positive is money in); the page only converts what a
// person types.

import type { components } from './api/schema';
import { exactMoney, showsUndo } from './expectedMatch.ts';
import { centsToInput, formatBp, parseDollars, parseDollarsOrZero, parsePercent } from './money.ts';
import { formatDate } from './dates.svelte.ts';
import { ordinal } from './financeday.ts';
import { formatMoney } from './overview.ts';

type Kind = components['schemas']['AccountKind'];
type Rights = components['schemas']['Rights'];
type Source = components['schemas']['Transaction']['source'];
type Details = components['schemas']['AccountDetails'];
type EntryInput = components['schemas']['EntryInput'];
type LinkSummary = components['schemas']['LinkSummary'];
type Repeat = components['schemas']['Repeat'];

/** Kinds whose balance is an amount owed. */
export const owedKinds: ReadonlySet<Kind> = new Set(['card', 'loan', 'promotion']);

/** Whether rights allow changes: the owner and edit shares. */
export function canEdit(rights: Rights): boolean {
	return rights === 'owner' || rights === 'edit';
}

/** The query that lists an account's transactions since a day, when given. */
export function sinceQuery(since: string | null): string {
	return since ? `?since=${since}` : '';
}

type Row = { source: Source; pending: boolean; interest?: boolean; billDue?: boolean };

/**
 * The controls a row gets. A synced row has none: the bank's data is never
 * writable. Neither has a bill's due date, which changes on its bill. A manually
 * added or expected row can be changed and removed, only with edit rights.
 */
export function rowControls(t: Row, editable: boolean): { edit: boolean; remove: boolean } {
	if (!editable || t.source === 'synced' || t.billDue) return { edit: false, remove: false };
	return { edit: true, remove: true };
}

/**
 * What a transaction row notes beside its description: that it has not
 * posted yet, that it was added manually, or how an expected one repeats.
 * The date has its own column.
 */
export function rowNote(t: Row & { repeat: Repeat }): string {
	if (t.pending) return 'Not posted yet';
	if (t.source === 'manual') return 'Added manually';
	if (t.source !== 'expected') return '';
	return repeatText[t.repeat];
}

const repeatText: Record<Repeat, string> = {
	none: '',
	monthly: 'Every month',
	yearly: 'Every year'
};

/** The label a row carries: Pending, Expected, Interest (on a savings account), or none. */
export function rowTag(t: Row): 'Pending' | 'Expected' | 'Interest' | null {
	if (t.source === 'expected') return 'Expected';
	if (t.pending) return 'Pending';
	return t.interest ? 'Interest' : null;
}

/**
 * What a row offers about 0% promotions on a card: 'promotion' tags a
 * charge a promotion was made from, for everyone; 'mark' offers the gift
 * button on another posted charge, with edit rights. Money in, pending and
 * expected rows, and a charge that pays another account, get nothing.
 */
export function promoAction(
	t: Row & { id: number; amountCents: number; links?: { kind: string }[] },
	promotable: boolean,
	promoted: ReadonlySet<number>
): 'mark' | 'promotion' | null {
	if (promoted.has(t.id)) return 'promotion';
	if (!promotable || t.source === 'expected' || t.pending || t.amountCents >= 0) return null;
	if (t.links?.some((l) => l.kind === 'payment')) return null;
	return 'mark';
}

/**
 * The interest control a row gets on a savings account, with edit rights:
 * Not interest ('unmark') on a row that counts as interest, Mark as interest
 * ('mark') on other posted money in. Expected and pending rows get none: a
 * pending row can be marked once it has posted.
 */
export function interestAction(
	t: Row & { amountCents: number },
	savings: boolean,
	editable: boolean
): 'mark' | 'unmark' | null {
	if (!savings || !editable) return null;
	if (t.interest) return 'unmark';
	if (t.source === 'expected' || t.pending || t.amountCents <= 0) return null;
	return 'mark';
}

/**
 * What a row is linked to, as far as the caller may see: its name and, after
 * it, its kind, the way a match reads "Car insurance (expected)". Without a
 * name, the kind alone.
 */
export function linkTarget(l: LinkSummary): { name: string; kind: LinkSummary['kind'] | null } {
	if (l.targetName) return { name: l.targetName, kind: l.kind };
	const alone = {
		bill: 'Split bill',
		split: 'A split',
		payment: 'A payment',
		transfer: 'A transfer',
		expected: 'An expected transaction',
		pay: 'Pay'
	}[l.kind];
	return { name: alone, kind: null };
}

/**
 * A link kind's tag word on the transaction's line. A transaction linked to an
 * expected one was Planned; Expected is the tag of an expected
 * transaction itself, one that has not happened.
 */
export function kindTag(kind: LinkSummary['kind']): string {
	return {
		bill: 'Bill',
		split: 'Split',
		payment: 'Payment',
		transfer: 'Transfer',
		expected: 'Planned',
		pay: 'Pay'
	}[kind];
}

/**
 * The tags a transaction's line shows for its links: each kind once, in
 * link order, then whether any link or its match was made automatically.
 */
export function linkTags(t: {
	match?: components['schemas']['ExpectedMatch'];
	links: LinkSummary[];
}): { kinds: LinkSummary['kind'][]; automatic: boolean } {
	const kinds: LinkSummary['kind'][] = [];
	for (const l of t.links) if (!kinds.includes(l.kind)) kinds.push(l.kind);
	const matched = t.match?.pay ? 'pay' : t.match?.bill ? 'bill' : 'expected';
	if (t.match && !kinds.includes(matched)) kinds.push(matched);
	const automatic = (t.match?.automatic ?? false) || t.links.some((l) => l.automatic);
	return { kinds, automatic };
}

/**
 * The quiet note on a payment's line: the account it paid, as the
 * receiving account's row says where the money came from. Empty without a
 * payment link.
 */
export function paidToNote(t: { links: LinkSummary[] }): string {
	const pay = t.links.find((l) => l.kind === 'payment');
	if (!pay) return '';
	return `To ${pay.targetName ?? 'an account not shared with you'}`;
}

/** linkTarget as one line of text. */
export function linkText(l: LinkSummary): string {
	const { name, kind } = linkTarget(l);
	return kind ? `${name} (${kind})` : name;
}

/**
 * The link a row's Undo link or Unlink removes, shown with that button on
 * its line, or undefined when the person may remove none.
 */
export function removableLink(links: LinkSummary[], editable: boolean): LinkSummary | undefined {
	return links.find((l) => canUndo(l, links, editable) || canUnlink(l, links, editable));
}

/**
 * Whether a link gets Undo: only an automatic one, only with edit rights,
 * and only the link that unlinking the row removes. That is the row's bill
 * link when it has one, which needs membership of the bill's group (a member
 * sees its group); else its payment link and transfer pair.
 */
export function canUndo(l: LinkSummary, links: LinkSummary[], editable: boolean): boolean {
	return l.automatic && removable(l, links, editable);
}

/**
 * Whether a hand-made link gets Unlink, by the same rule as Undo: an
 * automatic link gets Undo instead.
 */
export function canUnlink(l: LinkSummary, links: LinkSummary[], editable: boolean): boolean {
	return !l.automatic && removable(l, links, editable);
}

/**
 * The row menu's item that removes a row's links and match, all in one
 * request: Undo link for a match or an automatic link, Unlink for a
 * hand-made one, or null when there is nothing the person may remove.
 */
export function unlinkLabel(
	t: { match?: components['schemas']['ExpectedMatch']; links: LinkSummary[] },
	editable: boolean
): 'Undo link' | 'Unlink' | null {
	if (t.match && showsUndo(t.match, 'account', editable)) return 'Undo link';
	for (const l of t.links) {
		if (canUndo(l, t.links, editable)) return 'Undo link';
		if (canUnlink(l, t.links, editable)) return 'Unlink';
	}
	return null;
}

/**
 * The name a transaction row shows: a charge matched to an expected
 * transaction goes by that expected transaction's name; its own description
 * shows when the row opens, as Actual description.
 */
export function shownDescription(t: {
	description: string;
	match?: components['schemas']['ExpectedMatch'];
}): string {
	return t.match?.description ?? t.description;
}

/**
 * Whether a row shows the yellow triangle: something waits on the person. That is
 * a suggestion for it, a match more than 1% off waiting for Got it, or the
 * question about a repeating expected amount. Only edit rights can answer.
 */
export function needsAction(
	t: { match?: components['schemas']['ExpectedMatch'] },
	suggested: boolean,
	editable: boolean
): boolean {
	if (!editable) return false;
	return suggested || t.match?.state === 'different' || t.match?.state === 'offer';
}

/** A part of a help tip's sentence; value marks a name, amount or date from the data. */
export type HelpPart = { text: string; value?: boolean };

/** Where an account's list starts, for its last row. */
type ListStart = { label: string; on: string; cents: number };

/**
 * The last row of an account's list, so the amounts add up to its balance:
 * a manual account's balance when it was added to myFi, or a synced
 * account's balance before the transactions the bank sent. Shown once the
 * last page is loaded, and only from since to until when set. Null when there is
 * none: a synced account whose transactions make the whole balance.
 */
export function listStart(
	a: {
		startingBalanceCents?: number;
		startingOn?: string;
		earlierBalanceCents?: number;
		earlierOn?: string;
	},
	since: string | null,
	more: boolean,
	until: string | null = null
): ListStart | null {
	let start: ListStart | null = null;
	if (a.startingBalanceCents != null && a.startingOn)
		start = { label: 'Account added to myFi', on: a.startingOn, cents: a.startingBalanceCents };
	else if (a.earlierBalanceCents != null && a.earlierOn)
		start = { label: 'Balance before these', on: a.earlierOn, cents: a.earlierBalanceCents };
	if (!start || more || (since && start.on < since) || (until && start.on > until)) return null;
	return start;
}

/** A row of the transaction list: a transaction, or a payment linked from another account. */
type ListItem<T, P> = { t: T } | { p: P };

/**
 * The transaction list's rows with the payments linked to a manual account
 * among them, newest first; a payment follows the rows of its own day. Only
 * payments in the balance as rows of their own show (inBalance): on a
 * synced account the bank sends its own payment rows. With since or until, none
 * outside them; while more rows are to load, none older than the last loaded.
 */
export function listItems<
	T extends { postedOn: string },
	P extends { postedOn: string; inBalance: boolean }
>(
	rows: T[],
	payments: P[],
	more: boolean,
	since: string | null,
	until: string | null = null
): ListItem<T, P>[] {
	const oldest = more && rows.length > 0 ? rows[rows.length - 1]!.postedOn : null;
	const pays = payments
		.filter(
			(p) =>
				p.inBalance &&
				(!since || p.postedOn >= since) &&
				(!until || p.postedOn <= until) &&
				(!oldest || p.postedOn >= oldest)
		)
		.sort((a, b) => (a.postedOn < b.postedOn ? 1 : a.postedOn > b.postedOn ? -1 : 0));
	const out: ListItem<T, P>[] = [];
	let i = 0;
	for (const t of rows) {
		while (i < pays.length && pays[i]!.postedOn > t.postedOn) out.push({ p: pays[i++]! });
		out.push({ t });
	}
	while (i < pays.length) out.push({ p: pays[i++]! });
	return out;
}

/** What an empty transaction list says. */
export function emptyListText(
	manual: boolean,
	since: string | null,
	until: string | null = null
): string {
	if (until) return 'No transactions on these dates.';
	if (since) return 'No transactions since then.';
	return manual ? 'No transactions yet.' : 'The bank has sent no transactions for this account.';
}

/**
 * The tip beside Paid another way: when to use it, and what it does to an
 * expected transaction, an amount due, or a promotion's payoff.
 */
export function paidAnotherWayHelp(what: 'expected' | 'due' | 'payoff'): HelpPart[] {
	const use =
		what === 'expected'
			? 'Use this when you paid it without a charge myFi can link: cash, or an account myFi does not track.'
			: 'Use this when you paid it without a payment myFi can link: cash, or an account myFi does not track.';
	const effect = {
		expected: ' A repeating one moves to its next date. A one-off one is removed.',
		due: ' It no longer shows as overdue.',
		payoff: ' The promotion counts as paid off.'
	}[what];
	return [{ text: use + effect }];
}

/**
 * What Undo link does to this row, for its help tip, or null
 * when the row has no Undo link.
 */
export function undoLinkHelp(
	t: {
		description: string;
		match?: components['schemas']['ExpectedMatch'];
		links: LinkSummary[];
	},
	editable: boolean
): HelpPart[] | null {
	if (unlinkLabel(t, editable) !== 'Undo link') return null;
	const v = (text: string): HelpPart => ({ text, value: true });
	const p = (text: string): HelpPart => ({ text });
	if (t.match) {
		const m = t.match;
		return [
			p('Removes the link between '),
			v(t.description),
			p(m.pay ? ' and the pay ' : m.bill ? ' and the bill ' : ' and the expected transaction '),
			v(m.description),
			p('.')
		];
	}
	const l = t.links.find((x) => canUndo(x, t.links, editable));
	if (!l) return null;
	return [
		p('Removes the link between '),
		v(t.description),
		p(' and '),
		v(linkText(l)),
		p('. It goes back to Suggestions, and myFi does not link it automatically again.')
	];
}

function removable(l: LinkSummary, links: LinkSummary[], editable: boolean): boolean {
	if (!editable) return false;
	if (l.kind === 'bill' || l.kind === 'split') return l.groupId != null;
	return !links.some((x) => x.kind === 'bill');
}

/**
 * The note under an amount due: its finance day, its planned payment, and
 * whether it was marked paid another way, joined with commas. currency is the
 * account's.
 */
export function dueNote(
	d: {
		financeDay?: string;
		plannedCents?: number;
		handled: boolean;
		onFinanceDay?: boolean;
	},
	currency: string
): string {
	const parts: string[] = [];
	if (d.onFinanceDay) parts.push('Paid in full every finance day');
	else if (d.financeDay) parts.push(`Finance day ${formatDate(d.financeDay)}`);
	if (d.plannedCents != null)
		parts.push(`Planned payment ${formatMoney(d.plannedCents, currency)}`);
	if (d.handled) parts.push('Paid another way');
	return parts.join(', ');
}

/**
 * A transaction added manually. repeat is there only for an expected one: a
 * manually added transaction never repeats.
 */
export type EntryForm = {
	description: string;
	amount: string;
	direction: 'in' | 'out';
	date: string;
	repeat?: Repeat;
};

/** An entry form as the API takes it: money out is negative. */
export function entryInput(
	f: EntryForm
): { input: EntryInput } | { errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	const description = f.description.trim();
	if (!description) errors.description = 'Enter a description.';
	const amount = parseDollars(f.amount);
	if ('error' in amount) errors.amount = amount.error;
	if (!f.date) errors.date = 'Enter a date.';
	if (Object.keys(errors).length > 0 || 'error' in amount) return { errors };
	const cents = f.direction === 'out' ? -amount.cents : amount.cents;
	const input: EntryInput = { description, amountCents: cents, postedOn: f.date };
	if (f.repeat) input.repeat = f.repeat;
	return { input };
}

/**
 * Where a transaction typed on an account goes: a manual account takes one
 * dated today or earlier that does not repeat as a transaction (entries);
 * a later or repeating one, and every one on a synced account, has not happened
 * yet. Money in is then expected, and money out is a bill paid from the account.
 * today is the viewer's, as YYYY-MM-DD.
 */
export function entryTarget(
	input: EntryInput,
	today: string,
	manual: boolean
): 'entries' | 'expected' | 'bills' {
	const repeats = input.repeat != null && input.repeat !== 'none';
	if (manual && !repeats && input.postedOn <= today) return 'entries';
	return input.amountCents < 0 ? 'bills' : 'expected';
}

/** What an entry form reads about an account that may be on the other side. */
export type OtherAccount = {
	id: number;
	shownName: string;
	kind: Kind;
	currency: string;
	manual: boolean;
	hidden: boolean;
	rights: Rights;
};

/**
 * The accounts that can be on the other side of a transaction typed on
 * account: ones the person can edit, not hidden, in the same currency.
 * Money never comes from a synced card, loan or promotion this way.
 */
export function otherSideChoices(
	list: OtherAccount[],
	account: { id: number; currency: string },
	direction: 'in' | 'out'
): OtherAccount[] {
	return list.filter(
		(a) =>
			a.id !== account.id &&
			a.currency === account.currency &&
			!a.hidden &&
			canEdit(a.rights) &&
			(a.manual || direction === 'out' || !owedKinds.has(a.kind))
	);
}

/** The form for an existing entry, with the repeat of an expected one. */
export function entryFormOf(t: {
	description: string;
	amountCents: number;
	postedOn: string;
	source: Source;
	repeat: Repeat;
}): EntryForm {
	const f: EntryForm = {
		description: t.description,
		amount: centsToInput(Math.abs(t.amountCents)),
		direction: t.amountCents < 0 ? 'out' : 'in',
		date: t.postedOn
	};
	if (t.source === 'expected') f.repeat = t.repeat;
	return f;
}

const zero = /^\$?0*(\.0{0,2})?$/;

/** Dollars typed as an amount that may be 0. */
function parseAmountOrZero(s: string): { cents: number } | { error: string } {
	const t = s.trim();
	if (t !== '' && t !== '$' && zero.test(t)) return { cents: 0 };
	return parseDollars(t);
}

/**
 * A card, loan or promotion balance typed as dollars, as a balance with the
 * bank's sign: owed is negative, a credit positive.
 */
export function parseOwed(s: string, credit = false): { cents: number } | { error: string } {
	const r = parseAmountOrZero(s);
	if ('error' in r || r.cents === 0) return r;
	return { cents: credit ? r.cents : -r.cents };
}

/** A balance as the Adjust fields show it: the amount, and whether it is a credit. */
export function owedInput(balanceCents: number): { amount: string; credit: boolean } {
	return { amount: centsToInput(Math.abs(balanceCents)), credit: balanceCents > 0 };
}

/** The form for a payment of all a card, loan or promotion owes, or null when nothing is owed. */
export function payoffEntry(a: {
	kind: Kind;
	balanceCents: number;
}): Pick<EntryForm, 'description' | 'amount' | 'direction'> | null {
	if (!owedKinds.has(a.kind) || a.balanceCents >= 0) return null;
	return { description: 'Payment', amount: centsToInput(-a.balanceCents), direction: 'in' };
}

/** A predicted balance as people read it: negative when owed. */
export function predictionLabel(p: { balanceCents: number }, currency: string): string {
	return formatMoney(p.balanceCents, currency);
}

/**
 * A new account's starting balance with the bank's sign: what a card, loan
 * or promotion owes is negative, a cash balance positive. flipped is the
 * other way round: a card, loan or promotion in credit, or an overdrawn
 * checking or savings account.
 */
export function startingBalance(
	kind: Kind,
	s: string,
	flipped = false
): { cents: number } | { error: string } {
	if (owedKinds.has(kind)) return parseOwed(s, flipped);
	const r = parseAmountOrZero(s);
	if ('error' in r || !flipped || r.cents === 0) return r;
	return { cents: -r.cents };
}

/** The day before an ISO day: "2026-03-01" gives "2026-02-28". */
export function dayBefore(d: string): string {
	const [y, m, day] = d.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1, day - 1)).toISOString().slice(0, 10);
}

export type DetailsForm = {
	dueDay: string;
	rate: string;
	minForm: 'amount' | 'percent';
	minAmount: string;
	minPercent: string;
	minFloor: string;
	payment: string;
	/** How a card is paid; payment is its set amount. */
	cardPayment: components['schemas']['CardPayment'];
	endForm: 'term' | 'payoff';
	term: string;
	payoffOn: string;
	promoEndOn: string;
	postRate: string;
	/** A promotion account's purchase date, amount and payoff days. */
	purchaseOn: string;
	purchase: string;
	payoffDays: string;
	/** A loan's type ('' until chosen), original amount and first payment date. */
	loanType: components['schemas']['LoanType'] | '';
	original: string;
	firstPaymentOn: string;
	/** The paying account's ID, or '' for none. */
	paidFrom: string;
};

function bpInput(bp: number | undefined): string {
	return bp == null ? '' : formatBp(bp).slice(0, -1);
}

function centsField(c: number | undefined): string {
	return c == null ? '' : centsToInput(c);
}

/** Payoff days a new promotion starts with. */
export const defaultPayoffDays = '30';

/**
 * The details form for a kind, filled from saved details when there are
 * some. A promotion account without details starts at 30 payoff days.
 */
export function detailsFormOf(kind: Kind, d?: Details): DetailsForm {
	return {
		dueDay: d ? String(d.dueDay) : '',
		rate: d ? bpInput(d.rateBp) : '',
		minForm: d?.minPaymentBp != null ? 'percent' : 'amount',
		minAmount: centsField(d?.minPaymentCents),
		minPercent: bpInput(d?.minPaymentBp),
		minFloor: centsField(d?.minPaymentFloorCents),
		payment: centsField(d?.paymentCents),
		cardPayment: d?.cardPayment ?? 'dueDate',
		endForm: d?.payoffOn ? 'payoff' : 'term',
		term: d?.termMonths != null ? String(d.termMonths) : '',
		payoffOn: d?.payoffOn ?? '',
		promoEndOn: d?.promoEndOn ?? '',
		postRate: bpInput(d?.postPromoRateBp),
		purchaseOn: d?.purchaseOn ?? '',
		purchase: centsField(d?.purchaseCents),
		payoffDays:
			d?.payoffDays != null
				? String(d.payoffDays)
				: !d && kind === 'promotion'
					? defaultPayoffDays
					: '',
		loanType: d?.loanType ?? '',
		original: centsField(d?.originalCents),
		firstPaymentOn: d?.firstPaymentOn ?? '',
		paidFrom: d?.paidFromAccountId != null ? String(d.paidFromAccountId) : ''
	};
}

/**
 * The details form as the API takes it, for a kind. A 0% promotion account
 * is sent at rate 0. Each field that does not parse gets a message.
 */
export function detailsToInput(
	kind: Kind,
	f: DetailsForm
): { details: Details } | { errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	const dueDay = /^\d{1,2}$/.test(f.dueDay.trim()) ? parseInt(f.dueDay, 10) : 0;
	if (dueDay < 1 || dueDay > 31) errors.dueDay = 'Choose a due day from 1 to 31.';
	const details: Details = { dueDay, rateBp: 0 };

	const percent = (field: keyof DetailsForm & string, s: string): number | undefined => {
		const r = parsePercent(s);
		if ('error' in r) {
			errors[field] = r.error;
			return undefined;
		}
		return r.bp;
	};
	const dollars = (field: string, s: string): number | undefined => {
		const r = parseDollars(s);
		if ('error' in r) {
			errors[field] = r.error;
			return undefined;
		}
		return r.cents;
	};

	if (kind === 'card' || kind === 'loan') details.rateBp = percent('rate', f.rate) ?? 0;

	if (kind === 'card') {
		if (f.minForm === 'amount') {
			details.minPaymentCents = dollars('minAmount', f.minAmount);
		} else {
			const bp = percent('minPercent', f.minPercent);
			if (bp === 0) errors.minPercent = 'Enter a percentage from 0.01 to 100.';
			details.minPaymentBp = bp;
			if (f.minFloor.trim()) details.minPaymentFloorCents = dollars('minFloor', f.minFloor);
		}
		details.cardPayment = f.cardPayment;
		if (f.cardPayment === 'amount') details.paymentCents = dollars('payment', f.payment);
	} else if (kind === 'loan') {
		details.paymentCents = dollars('payment', f.payment);
	} else if (kind === 'promotion') {
		// Some lenders take no payment until the end.
		const r = parseDollarsOrZero(f.payment);
		if ('error' in r) errors.payment = r.error;
		else details.paymentCents = r.cents;
	}

	if (kind === 'loan') {
		if (f.loanType === '') errors.loanType = "Choose the loan's type.";
		else details.loanType = f.loanType;
		if (f.endForm === 'term') {
			const t = /^\d{1,4}$/.test(f.term.trim()) ? parseInt(f.term, 10) : 0;
			if (t < 1 || t > 1200) errors.term = 'Enter a term from 1 to 1200 months.';
			details.termMonths = t;
		} else {
			if (!f.payoffOn) errors.payoffOn = 'Enter the payoff date.';
			details.payoffOn = f.payoffOn;
		}
		// The start of the loan is optional; blank leaves it out.
		if (f.original.trim()) details.originalCents = dollars('original', f.original);
		if (f.firstPaymentOn) details.firstPaymentOn = f.firstPaymentOn;
	}

	if (kind === 'promotion') {
		if (!f.promoEndOn) errors.promoEndOn = 'Enter the promotion end date.';
		details.promoEndOn = f.promoEndOn;
		details.postPromoRateBp = percent('postRate', f.postRate);
		// The purchase and the payoff settings are optional; blank leaves them out.
		if (f.purchaseOn) details.purchaseOn = f.purchaseOn;
		if (f.purchase.trim()) details.purchaseCents = dollars('purchase', f.purchase);
		if (f.payoffDays.trim()) {
			const r = parsePayoffDays(f.payoffDays);
			if ('error' in r) errors.payoffDays = r.error;
			else details.payoffDays = r.days;
		}
	}
	if (f.paidFrom !== '') details.paidFromAccountId = Number(f.paidFrom);

	if (Object.keys(errors).length > 0) return { errors };
	// Drop fields left undefined, so the body holds only what the kind takes.
	const clean = Object.fromEntries(
		Object.entries(details).filter(([, v]) => v !== undefined)
	) as Details;
	return { details: clean };
}

/** The most days before its end date a promotion can be paid off. */
const maxPayoffDays = 1095;

/** Days before a promotion's end date to pay it off, from what a person typed. */
export function parsePayoffDays(s: string): { days: number } | { error: string } {
	const t = s.trim();
	const n = /^\d{1,4}$/.test(t) ? parseInt(t, 10) : 0;
	if (n < 1 || n > maxPayoffDays) return { error: `Enter 1 to ${maxPayoffDays} days.` };
	return { days: n };
}

/**
 * One label and value of an account's details. `unset` marks a value that stands for nothing
 * set.
 */
type DetailRow = { label: string; value: string; unset?: boolean };
/** A titled group of details rows. */
type DetailGroup = { title: string; rows: DetailRow[] };

const loanTypeNames: Record<NonNullable<Details['loanType']>, string> = {
	mortgage: 'Mortgage',
	auto: 'Auto',
	student: 'Student',
	personal: 'Personal',
	other: 'Other'
};

/** How a card is paid, in the order the form offers it. */
export const cardPayments: [components['schemas']['CardPayment'], string][] = [
	['dueDate', 'In full by the due date'],
	['financeDay', 'In full every finance day'],
	['amount', 'A set amount each month']
];

function cardPaymentText(d: Details, currency: string): string {
	if (d.cardPayment === 'amount' && d.paymentCents != null)
		return `${formatMoney(d.paymentCents, currency)} each month`;
	return cardPayments.find(([v]) => v === (d.cardPayment ?? 'dueDate'))![1];
}

const notSet: DetailRow = { label: '', value: 'Not set', unset: true };

function row(label: string, value: string | null | undefined): DetailRow {
	return value ? { label, value } : { ...notSet, label };
}

/**
 * The saved details of a card, loan or promotion account, as groups of
 * labels and values: Payment first, then Interest, Loan, or Promotion and
 * Payoff. A value that is not set reads "Not set". nameOf names the paying
 * account; when it cannot, the account is not shared with the reader. The
 * amounts are in currency, the account's.
 */
export function detailGroups(
	kind: Kind,
	d: Details,
	currency: string,
	nameOf: (id: number) => string | undefined = () => undefined
): DetailGroup[] {
	const payment: DetailRow[] = [{ label: 'Due', value: `${ordinal(d.dueDay)} of each month` }];
	if (d.minPaymentCents != null)
		payment.push(row('Minimum', formatMoney(d.minPaymentCents, currency)));
	if (d.minPaymentBp != null) {
		const floor =
			d.minPaymentFloorCents != null
				? `, at least ${formatMoney(d.minPaymentFloorCents, currency)}`
				: '';
		payment.push(row('Minimum', `${formatBp(d.minPaymentBp)} of the balance${floor}`));
	}
	if (kind === 'card') payment.push(row('How you pay it', cardPaymentText(d, currency)));
	else
		payment.push(
			row('Payment', d.paymentCents != null ? formatMoney(d.paymentCents, currency) : null)
		);
	if (d.paidFromAccountId == null) payment.push(row('Paid from', null));
	else {
		const name = nameOf(d.paidFromAccountId);
		payment.push(
			name
				? { label: 'Paid from', value: name }
				: { label: 'Paid from', value: 'An account not shared with you', unset: true }
		);
	}
	const groups: DetailGroup[] = [{ title: 'Payment', rows: payment }];
	if (kind !== 'promotion')
		groups.push({ title: 'Interest', rows: [row('Rate', formatBp(d.rateBp))] });
	if (kind === 'loan') {
		groups.push({
			title: 'Loan',
			rows: [
				row('Type', d.loanType ? loanTypeNames[d.loanType] : null),
				row('Borrowed', d.originalCents != null ? exactMoney(d.originalCents, currency) : null),
				row('First payment', d.firstPaymentOn ? formatDate(d.firstPaymentOn) : null),
				d.payoffOn
					? row('Paid off by', formatDate(d.payoffOn))
					: row('Term', d.termMonths != null ? `${d.termMonths} months` : null)
			]
		});
	}
	if (kind === 'promotion') {
		groups.push(
			{
				title: 'Promotion',
				rows: [
					row('Bought', d.purchaseOn ? formatDate(d.purchaseOn) : null),
					row(
						'Purchase amount',
						d.purchaseCents != null ? formatMoney(d.purchaseCents, currency) : null
					),
					row('Ends', d.promoEndOn ? formatDate(d.promoEndOn) : null),
					row('Rate after', d.postPromoRateBp != null ? formatBp(d.postPromoRateBp) : null)
				]
			},
			{
				title: 'Payoff',
				rows: [
					row(
						'Pay off',
						d.payoffDays != null ? `${d.payoffDays} days before the end` : 'By the end date'
					)
				]
			}
		);
	}
	return groups;
}

type PaidFromCandidate = {
	kind: Kind;
	rights: Rights;
	hidden: boolean;
	currency: string;
};

/**
 * The accounts a card, loan or promotion can be paid from:
 * US dollar checking and savings accounts the person can edit, not hidden.
 */
export function paidFromChoices<T extends PaidFromCandidate>(list: T[]): T[] {
	return list.filter(
		(a) =>
			(a.kind === 'checking' || a.kind === 'savings') &&
			a.currency === 'USD' &&
			!a.hidden &&
			canEdit(a.rights)
	);
}
