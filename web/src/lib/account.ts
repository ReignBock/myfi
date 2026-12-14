// The account screen: who may change what, how rows and amounts read, and
// the forms for entries, balances and details. The server does every sum and
// keeps the bank's sign (positive is money in); the page only converts what a
// person types.

import type { components } from './api/schema';
import { centsToInput } from './billForm.ts';
import { formatBp, formatCents, parseDollars, parsePercent } from './money.ts';
import { shortDate } from './months.ts';

type Kind = components['schemas']['AccountKind'];
type Rights = components['schemas']['Rights'];
type Source = components['schemas']['Transaction']['source'];
type Details = components['schemas']['AccountDetails'];
type EntryInput = components['schemas']['EntryInput'];
type LinkSummary = components['schemas']['LinkSummary'];

/** Kinds whose balance is an amount owed. */
export const owedKinds: ReadonlySet<Kind> = new Set(['card', 'loan', 'promotion']);

/** Whether rights allow changes: the owner and edit shares. */
export function canEdit(rights: Rights): boolean {
	return rights === 'owner' || rights === 'edit';
}

/**
 * Where an amount due's transactions start: the newest linked payment, else
 * the due date before this one, else null (all of them).
 */
export function dueSince(
	payments: { postedOn: string }[],
	due: { dueOn: string }[],
	dueOn: string
): string | null {
	let since: string | null = null;
	for (const p of payments) if (since === null || p.postedOn > since) since = p.postedOn;
	if (since !== null) return since;
	for (const d of due) if (d.dueOn < dueOn && (since === null || d.dueOn > since)) since = d.dueOn;
	return since;
}

/** The query that lists an account's transactions since a day, when given. */
export function sinceQuery(since: string | null): string {
	return since ? `?since=${since}` : '';
}

type Row = { source: Source; pending: boolean };

/**
 * The controls a row gets. A synced row has none: the bank's data is never
 * writable. A hand-entered row can be changed and removed, an expected row
 * removed, both only with edit rights.
 */
export function rowControls(t: Row, editable: boolean): { edit: boolean; remove: boolean } {
	if (!editable || t.source === 'synced') return { edit: false, remove: false };
	return { edit: t.source === 'manual', remove: true };
}

/** The label a row carries: Pending, Expected, or none. */
export function rowTag(t: Row): 'Pending' | 'Expected' | null {
	if (t.source === 'expected') return 'Expected';
	return t.pending ? 'Pending' : null;
}

/** What a row is linked to, as far as the caller may see. */
export function linkText(l: LinkSummary): string {
	switch (l.kind) {
		case 'bill':
			return l.targetName ? `Bill: ${l.targetName}` : 'Shared bill';
		case 'payment':
			return l.targetName ? `Payment to ${l.targetName}` : 'Payment';
		case 'transfer':
			return l.targetName ? `Transfer with ${l.targetName}` : 'Transfer';
	}
}

/**
 * Whether a link gets Undo: only an automatic one, only with edit rights,
 * and for a bill only for a member of its group (a member sees its group).
 */
export function canUndo(l: LinkSummary, editable: boolean): boolean {
	return editable && l.automatic && (l.kind !== 'bill' || l.groupId != null);
}

export type EntryForm = {
	description: string;
	amount: string;
	direction: 'in' | 'out';
	date: string;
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
	return { input: { description, amountCents: cents, postedOn: f.date } };
}

/** The form for an existing entry. */
export function entryFormOf(t: {
	description: string;
	amountCents: number;
	postedOn: string;
}): EntryForm {
	return {
		description: t.description,
		amount: centsToInput(Math.abs(t.amountCents)),
		direction: t.amountCents < 0 ? 'out' : 'in',
		date: t.postedOn
	};
}

const zero = /^\$?0*(\.0{0,2})?$/;

/** Dollars typed as an amount that may be 0. */
function parseAmountOrZero(s: string): { cents: number } | { error: string } {
	const t = s.trim();
	if (t !== '' && t !== '$' && zero.test(t)) return { cents: 0 };
	return parseDollars(t);
}

/** What is owed, typed as dollars, as a balance with the bank's sign. */
export function parseOwed(s: string): { cents: number } | { error: string } {
	const r = parseAmountOrZero(s);
	return 'error' in r ? r : { cents: r.cents === 0 ? 0 : -r.cents };
}

/** An owed balance as the Adjust field shows it. A credit is owed nothing. */
export function owedInput(balanceCents: number): string {
	return centsToInput(Math.max(0, -balanceCents));
}

/** A predicted balance as people read it: what is owed. */
export function predictionLabel(p: { balanceCents: number }): string {
	return `Owes ${formatCents(Math.max(0, -p.balanceCents))}`;
}

/**
 * A new account's starting balance with the bank's sign: what a card, loan
 * or promotion owes is negative, a cash balance positive.
 */
export function startingBalance(kind: Kind, s: string): { cents: number } | { error: string } {
	if (owedKinds.has(kind)) return parseOwed(s);
	return parseAmountOrZero(s);
}

export type DetailsForm = {
	dueDay: string;
	rate: string;
	minForm: 'amount' | 'percent';
	minAmount: string;
	minPercent: string;
	minFloor: string;
	payment: string;
	endForm: 'term' | 'payoff';
	term: string;
	payoffOn: string;
	promoEndOn: string;
	postRate: string;
};

function bpInput(bp: number | undefined): string {
	return bp == null ? '' : formatBp(bp).slice(0, -1);
}

function centsField(c: number | undefined): string {
	return c == null ? '' : centsToInput(c);
}

/** The details form for a kind, filled from saved details when there are some. */
export function detailsFormOf(_kind: Kind, d?: Details): DetailsForm {
	return {
		dueDay: d ? String(d.dueDay) : '',
		rate: d ? bpInput(d.rateBp) : '',
		minForm: d?.minPaymentBp != null ? 'percent' : 'amount',
		minAmount: centsField(d?.minPaymentCents),
		minPercent: bpInput(d?.minPaymentBp),
		minFloor: centsField(d?.minPaymentFloorCents),
		payment: centsField(d?.paymentCents),
		endForm: d?.payoffOn ? 'payoff' : 'term',
		term: d?.termMonths != null ? String(d.termMonths) : '',
		payoffOn: d?.payoffOn ?? '',
		promoEndOn: d?.promoEndOn ?? '',
		postRate: bpInput(d?.postPromoRateBp)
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
	} else if (kind === 'loan' || kind === 'promotion') {
		details.paymentCents = dollars('payment', f.payment);
	}

	if (kind === 'loan') {
		if (f.endForm === 'term') {
			const t = /^\d{1,4}$/.test(f.term.trim()) ? parseInt(f.term, 10) : 0;
			if (t < 1 || t > 1200) errors.term = 'Enter a term from 1 to 1200 months.';
			details.termMonths = t;
		} else {
			if (!f.payoffOn) errors.payoffOn = 'Enter the payoff date.';
			details.payoffOn = f.payoffOn;
		}
	}

	if (kind === 'promotion') {
		if (!f.promoEndOn) errors.promoEndOn = 'Enter the promotion end date.';
		details.promoEndOn = f.promoEndOn;
		details.postPromoRateBp = percent('postRate', f.postRate);
	}

	if (Object.keys(errors).length > 0) return { errors };
	// Drop fields left undefined, so the body holds only what the kind takes.
	const clean = Object.fromEntries(
		Object.entries(details).filter(([, v]) => v !== undefined)
	) as Details;
	return { details: clean };
}

/** "2027-06-01" becomes "Jun 1, 2027". */
export function longDate(d: string): string {
	return `${shortDate(d)}, ${d.slice(0, 4)}`;
}

/** Saved details as short sentences, in the order the form asks for them. */
export function detailsLines(kind: Kind, d: Details): string[] {
	const lines = [`Due on day ${d.dueDay} of each month.`];
	if (kind !== 'promotion') lines.push(`Interest rate ${formatBp(d.rateBp)}.`);
	if (d.minPaymentCents != null) lines.push(`Minimum payment ${formatCents(d.minPaymentCents)}.`);
	if (d.minPaymentBp != null) {
		const floor =
			d.minPaymentFloorCents != null ? `, at least ${formatCents(d.minPaymentFloorCents)}` : '';
		lines.push(`Minimum payment ${formatBp(d.minPaymentBp)} of the balance${floor}.`);
	}
	if (d.paymentCents != null) lines.push(`Payment ${formatCents(d.paymentCents)}.`);
	if (d.termMonths != null) lines.push(`Term ${d.termMonths} months.`);
	if (d.payoffOn) lines.push(`Paid off by ${longDate(d.payoffOn)}.`);
	if (d.promoEndOn) lines.push(`Promotion ends ${longDate(d.promoEndOn)}.`);
	if (d.postPromoRateBp != null)
		lines.push(`Rate after the promotion ${formatBp(d.postPromoRateBp)}.`);
	return lines;
}
