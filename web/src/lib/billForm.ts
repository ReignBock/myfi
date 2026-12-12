// The add and edit bill form: its starting values, its checks, and the
// request body it sends. Amounts stay text until they are parsed into cents.

import type { components } from './api/schema';
import { formatBp, parseDollars, parsePercent } from './money.ts';
import type { Me } from './session.ts';

type BillType = components['schemas']['BillType'];
type Group = components['schemas']['Group'];
type Portion = components['schemas']['Portion'];
export type BillInput = components['schemas']['BillInput'];

/**
 * One person's percentage as typed. former holds the name of someone who is
 * no longer in the group: their row is read-only.
 */
export type PortionText = { personId: number; percent: string; former?: string };

export type FormState = {
	/** The amount as typed, such as "42.50". */
	amount: string;
	payee: string;
	billTypeId: number | null;
	payerId: number | null;
	/** YYYY-MM-DD, as a date input gives it. */
	date: string;
	comment: string;
	/** "Change split for this bill" is on. */
	overrideSplit: boolean;
	portions: PortionText[];
	/** Today in the install time zone, for the date range. */
	today: string;
	/** An expected bill with no amount yet may stay without one. */
	amountOptional?: boolean;
	/** On an edit: the date saved now. Keeping it skips the range check. */
	originalDate?: string;
	/** On an edit: the bill type saved now. */
	originalTypeId?: number;
	/** On an edit: the bill's own percentages saved now. */
	ownPortions?: Portion[];
};

/** The longest payee and comment the server takes. */
export const maxPayee = 80;
export const maxComment = 500;

/** Active types, most used first, then by name, as the server orders them. */
export function activeTypes(types: BillType[]): BillType[] {
	return types
		.filter((t) => !t.archived)
		.sort((a, b) => b.useCount - a.useCount || a.name.localeCompare(b.name));
}

/** A type's percentages as text, one per member; a member it does not name gets 0. */
export function typePortions(type: BillType | undefined, members: { id: number }[]): PortionText[] {
	return members.map((m) => {
		const bp = type?.portions.find((p) => p.personId === m.id)?.bp ?? 0;
		return { personId: m.id, percent: formatBp(bp).slice(0, -1) };
	});
}

/** A new bill: today, me as payer, and the group's most used active type. */
export function defaults(me: Me, group: Group, types: BillType[]): FormState {
	const type = activeTypes(types)[0];
	const mine = group.members.find((m) => m.id === me.person?.id);
	return {
		amount: '',
		payee: '',
		billTypeId: type?.id ?? null,
		payerId: mine?.id ?? group.members[0]?.id ?? null,
		date: me.today,
		comment: '',
		overrideSplit: false,
		portions: typePortions(type, group.members),
		today: me.today
	};
}

function pad(n: number, width = 2): string {
	return String(n).padStart(width, '0');
}

// Adds months to a YYYY-MM-DD date the way Go's AddDate does: a day past the
// end of the month rolls into the next one.
function addMonths(date: string, months: number): string {
	const [y, m, d] = date.split('-').map((x) => parseInt(x, 10)) as [number, number, number];
	const t = new Date(Date.UTC(y, m - 1 + months, d));
	return `${pad(t.getUTCFullYear(), 4)}-${pad(t.getUTCMonth() + 1)}-${pad(t.getUTCDate())}`;
}

/** The dates a bill may take: 24 months before today to 12 months after. */
export function dateWindow(today: string): { first: string; last: string } {
	return { first: addMonths(today, -24), last: addMonths(today, 12) };
}

function length(s: string): number {
	return [...s].length;
}

/** The sum of the readable percentages, in basis points. */
export function portionsTotal(portions: PortionText[]): number {
	let total = 0;
	for (const p of portions) {
		const r = parsePercent(p.percent);
		if ('bp' in r) total += r.bp;
	}
	return total;
}

/**
 * The form's problems, by field: amount, payee, billTypeId, payerId, date,
 * comment, portions, and portion-<personId> for one percentage. Empty when
 * the form can be sent.
 */
export function validate(s: FormState): Record<string, string> {
	const errors: Record<string, string> = {};
	if (!(s.amountOptional && s.amount.trim() === '')) {
		const r = parseDollars(s.amount);
		if ('error' in r) errors.amount = r.error;
	}
	const payee = s.payee.trim();
	if (payee === '') errors.payee = 'Enter who was paid.';
	else if (length(payee) > maxPayee)
		errors.payee = `The payee must be at most ${maxPayee} characters.`;
	if (s.billTypeId == null) errors.billTypeId = 'Choose a bill type.';
	if (s.payerId == null) errors.payerId = 'Choose who paid.';
	if (s.date === '') {
		errors.date = 'Enter the date.';
	} else if (s.date !== s.originalDate) {
		const { first, last } = dateWindow(s.today);
		if (!/^\d{4}-\d{2}-\d{2}$/.test(s.date) || s.date < first || s.date > last) {
			errors.date = `The date must be from ${first} to ${last}.`;
		}
	}
	if (length(s.comment.trim()) > maxComment) {
		errors.comment = `The comment must be at most ${maxComment} characters.`;
	}
	if (s.overrideSplit) {
		let readable = true;
		for (const p of s.portions) {
			const r = parsePercent(p.percent);
			if ('error' in r) {
				errors[`portion-${p.personId}`] = r.error;
				readable = false;
			}
		}
		if (readable && portionsTotal(s.portions) !== 10000) {
			errors.portions = 'The percentages must add up to 100%.';
		} else if (readable && formerShare(s) && !keepsOwnSplit(s)) {
			// The server takes a new split only for current members.
			errors.portions =
				'Someone in this split has left the group, so the split can only stay as it is. Turn off "Change split for this bill" to use the bill type percentages.';
		}
	}
	return errors;
}

function samePortions(a: Portion[], b: Portion[]): boolean {
	const key = (ps: Portion[]) =>
		ps
			.filter((p) => p.bp > 0)
			.map((p) => `${p.personId}:${p.bp}`)
			.sort()
			.join(',');
	return key(a) === key(b);
}

/** Whether a bill's own percentages differ from its type's. */
export function splitChanged(own: Portion[], type: BillType | undefined): boolean {
	return !!type && !samePortions(own, type.portions);
}

// The typed percentages in basis points; an unreadable one counts as 0.
function typedPortions(portions: PortionText[]): Portion[] {
	return portions.map((p) => {
		const r = parsePercent(p.percent);
		return { personId: p.personId, bp: 'bp' in r ? r.bp : 0 };
	});
}

// Whether a former member keeps a share in the typed split.
function formerShare(s: FormState): boolean {
	return typedPortions(s.portions.filter((p) => p.former)).some((p) => p.bp > 0);
}

/**
 * Whether an edit keeps the bill's own split: same type, and the typed
 * percentages equal the saved ones. The server then keeps them as they are,
 * former members' shares included.
 */
export function keepsOwnSplit(s: FormState): boolean {
	return (
		!!s.ownPortions &&
		s.billTypeId === s.originalTypeId &&
		samePortions(typedPortions(s.portions), s.ownPortions)
	);
}

/**
 * The request body for a form that validate accepts. Portions go only with a
 * changed split, or on an edit that turns a changed split back to the type's.
 * A split equal to the bill's own goes without portions, so the server keeps
 * it, former members' shares included.
 */
export function toInput(s: FormState, types: BillType[]): BillInput {
	const body: BillInput = {
		billTypeId: s.billTypeId!,
		payee: s.payee.trim(),
		payerId: s.payerId!,
		date: s.date,
		comment: s.comment.trim()
	};
	if (s.amount.trim() !== '') {
		const r = parseDollars(s.amount);
		if ('cents' in r) body.actualCents = r.cents;
	}
	const current = s.portions.filter((p) => !p.former);
	if (s.overrideSplit) {
		if (!keepsOwnSplit(s)) body.portions = typedPortions(current);
	} else if (s.ownPortions && s.billTypeId === s.originalTypeId) {
		// The server keeps a bill's own split when the type stays: send the
		// type's split to restore it.
		const type = types.find((t) => t.id === s.billTypeId);
		if (type && splitChanged(s.ownPortions, type)) {
			body.portions = current.map((p) => ({
				personId: p.personId,
				bp: type.portions.find((x) => x.personId === p.personId)?.bp ?? 0
			}));
		}
	}
	return body;
}

/** The form field a server 422 names, or null when the form has no such field. */
export function formField(serverField: string | undefined): string | null {
	switch (serverField) {
		case 'actualCents':
			return 'amount';
		case 'payee':
		case 'billTypeId':
		case 'payerId':
		case 'date':
		case 'comment':
		case 'portions':
			return serverField;
		default:
			return null;
	}
}

/** Cents as the amount field shows them: 21250 is "212.50" and 21200 is "212". */
export function centsToInput(c: number): string {
	const cents = c % 100;
	return `${Math.floor(c / 100)}${cents ? '.' + String(cents).padStart(2, '0') : ''}`;
}

/**
 * A 422's message placed on its form field. A field the form does not show
 * goes to `top`, the message above the form.
 */
export function problemErrors(problem: {
	field?: string;
	detail?: string;
	title: string;
}): Record<string, string> {
	const message = problem.detail ?? problem.title;
	return { [formField(problem.field) ?? 'top']: message };
}
