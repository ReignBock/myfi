// Group settings: the checks and request bodies for the group name, bill
// types, and recurring bills. Amounts and percentages stay text until they
// are parsed into cents and basis points.

import type { components } from './api/schema';
import { formatBp, parseDollars, parsePercent } from './money.ts';
import { centsToInput, portionsTotal, type PortionText } from './billForm.ts';
import { nextMonth } from './months.ts';

type BillType = components['schemas']['BillType'];
type BillTypeInput = components['schemas']['BillTypeInput'];
type RecurringBill = components['schemas']['RecurringBill'];
type RecurringBillInput = components['schemas']['RecurringBillInput'];

/** The longest group and bill type name the server takes. */
export const maxName = 60;
/** The longest payee the server takes. */
export const maxPayee = 80;
/** How many people a group may have. */
export const maxMembers = 4;
/** How many months after this month a recurring bill may start. */
export const startMonthsAhead = 12;

function length(s: string): number {
	return [...s].length;
}

/** The problem with a group or bill type name, or null when it can be sent. */
export function nameError(name: string): string | null {
	const n = name.trim();
	if (n === '') return 'Enter a name.';
	if (length(n) > maxName) return `The name must be at most ${maxName} characters.`;
	return null;
}

/**
 * An even split of 100% over the members, as text. The basis points that do
 * not divide evenly go one each to the first members: 3 people get 33.34,
 * 33.33, and 33.33.
 */
export function evenPortions(members: { id: number }[]): PortionText[] {
	const n = members.length;
	if (n === 0) return [];
	const base = Math.floor(10000 / n);
	const extra = 10000 - base * n;
	return members.map((m, i) => ({
		personId: m.id,
		percent: formatBp(base + (i < extra ? 1 : 0)).slice(0, -1)
	}));
}

export type BillTypeForm = { name: string; portions: PortionText[] };

/** A bill type's percentages as text, one per member; a member it does not name gets 0. */
export function billTypeForm(type: BillType | null, members: { id: number }[]): BillTypeForm {
	if (!type) return { name: '', portions: evenPortions(members) };
	return {
		name: type.name,
		portions: members.map((m) => ({
			personId: m.id,
			percent: formatBp(type.portions.find((p) => p.personId === m.id)?.bp ?? 0).slice(0, -1)
		}))
	};
}

/**
 * The bill type form's problems, by field: name, portions, and
 * portion-<personId> for one percentage. Empty when the form can be sent.
 */
export function validateBillType(f: BillTypeForm): Record<string, string> {
	const errors: Record<string, string> = {};
	const name = nameError(f.name);
	if (name) errors.name = name;
	let readable = true;
	for (const p of f.portions) {
		const r = parsePercent(p.percent);
		if ('error' in r) {
			errors[`portion-${p.personId}`] = r.error;
			readable = false;
		}
	}
	if (readable && portionsTotal(f.portions) !== 10000) {
		errors.portions = 'The percentages must add up to 100%.';
	}
	return errors;
}

/** The request body for a bill type form that validateBillType accepts. */
export function toBillTypeInput(f: BillTypeForm): BillTypeInput {
	return {
		name: f.name.trim(),
		portions: f.portions.map((p) => {
			const r = parsePercent(p.percent);
			return { personId: p.personId, bp: 'bp' in r ? r.bp : 0 };
		})
	};
}

/**
 * The start months a recurring bill may take: from the group's current month
 * through 12 months after this month. keep, an edit's saved start month, is
 * always offered: keeping it is allowed even when it is earlier.
 */
export function startMonths(currentMonth: string, today: string, keep?: string): string[] {
	let last = today.slice(0, 7);
	for (let i = 0; i < startMonthsAhead; i++) last = nextMonth(last);
	const list: string[] = [];
	for (let m = currentMonth; m <= last && list.length <= 240; m = nextMonth(m)) list.push(m);
	if (keep && !list.includes(keep)) {
		list.push(keep);
		list.sort();
	}
	return list;
}

export type RecurringForm = {
	billTypeId: number | null;
	payee: string;
	payerId: number | null;
	/** The expected amount as typed, such as "1,850". */
	amount: string;
	/** The day of the month as typed, 1 to 31. */
	day: string;
	startMonth: string;
};

/** A new recurring bill's form, or an edit's with the saved values. */
export function recurringForm(
	r: RecurringBill | null,
	defaults: { billTypeId: number | null; payerId: number | null; startMonth: string }
): RecurringForm {
	if (!r) return { ...defaults, payee: '', amount: '', day: '1' };
	return {
		billTypeId: r.billTypeId,
		payee: r.payee,
		payerId: r.payerId,
		amount: centsToInput(r.expectedCents),
		day: String(r.dayOfMonth),
		startMonth: r.startMonth
	};
}

/**
 * The recurring bill form's problems, by field: billTypeId, payee, payerId,
 * amount, day, startMonth. Empty when the form can be sent.
 */
export function validateRecurring(f: RecurringForm): Record<string, string> {
	const errors: Record<string, string> = {};
	if (f.billTypeId == null) errors.billTypeId = 'Choose a bill type.';
	const payee = f.payee.trim();
	if (payee === '') errors.payee = 'Enter who is paid.';
	else if (length(payee) > maxPayee)
		errors.payee = `The payee must be at most ${maxPayee} characters.`;
	if (f.payerId == null) errors.payerId = 'Choose who usually pays.';
	const amount = parseDollars(f.amount);
	if ('error' in amount) errors.amount = amount.error;
	if (dayOf(f.day) == null) errors.day = 'Enter a day from 1 to 31.';
	if (f.startMonth === '') errors.startMonth = 'Choose the start month.';
	return errors;
}

function dayOf(s: string): number | null {
	const t = s.trim();
	if (!/^\d{1,2}$/.test(t)) return null;
	const d = parseInt(t, 10);
	return d >= 1 && d <= 31 ? d : null;
}

/** The request body for a recurring form that validateRecurring accepts. */
export function toRecurringInput(f: RecurringForm): RecurringBillInput {
	const amount = parseDollars(f.amount);
	return {
		billTypeId: f.billTypeId!,
		payee: f.payee.trim(),
		payerId: f.payerId!,
		expectedCents: 'cents' in amount ? amount.cents : 0,
		dayOfMonth: dayOf(f.day) ?? 0,
		startMonth: f.startMonth
	};
}

const fieldNames: Record<string, string> = {
	name: 'name',
	portions: 'portions',
	billTypeId: 'billTypeId',
	payee: 'payee',
	payerId: 'payerId',
	expectedCents: 'amount',
	dayOfMonth: 'day',
	startMonth: 'startMonth'
};

/**
 * A 422's message placed on its form field. A field the form does not show
 * goes to `top`, the message above the form.
 */
export function fieldErrors(problem: {
	field?: string;
	detail?: string;
	title: string;
}): Record<string, string> {
	const message = problem.detail ?? problem.title;
	const field = problem.field ? fieldNames[problem.field] : undefined;
	return { [field ?? 'top']: message };
}

/** 15 becomes "Day 15 each month". */
export function dayLabel(day: number): string {
	return `Day ${day} each month`;
}
