// The Bills screens: the list's rows and totals, the words of a bill, and the
// forms that add or change a bill, its split and one due date. Rights and
// states come from the server's answer. Amounts stay text until they are parsed.

import type { components } from './api/schema';
import {
	activeTypes,
	centsToInput,
	dateWindow,
	maxComment,
	portionsTotal,
	splitChanged,
	typePortions,
	type PortionText
} from './billForm.ts';
import { formatDate } from './dates.svelte.ts';
import { formatBp, formatSplit, parseDollars, parsePercent } from './money.ts';
import { monthName } from './months.ts';
import { formatMoney } from './overview.ts';

type Schemas = components['schemas'];
export type BillSummary = Schemas['BillSummary'];
export type BillDetail = Schemas['BillDetail'];
export type BillDue = Schemas['BillDue'];
export type BillSplit = Schemas['BillSplit'];
export type BillStatus = BillDue['status'];
type BillInput = Schemas['BillInput'];
type BillSplitInput = Schemas['BillSplitInput'];
type BillDueInput = Schemas['BillDueInput'];
type BillType = Schemas['BillType'];
type Repeat = Schemas['BillRepeat'];
type Account = Schemas['Account'];

/** One bill in the list, on its oldest unpaid due date. */
export type BillRow = {
	id: number;
	name: string;
	/** Null when nothing is due. A past bill has the day it was due or stopped. */
	dueOn: string | null;
	/** What it expects. A past bill has what was paid last, when that is known. */
	amountCents: number | null;
	currency: string;
	/** myFi predicts the amount. */
	predicted: boolean;
	paidFrom: string;
	split: string;
	/** Null when nothing is due. */
	status: BillStatus | null;
	/** What was paid of an unpaid due date. */
	paidCents: number;
	overdueCount: number;
	/** A past bill that was stopped, not paid. */
	stopped: boolean;
};

/** What was paid of a due date that is not paid in full. */
export function partPaid(d: Pick<BillDue, 'status' | 'expectedCents' | 'leftCents'>): number {
	if (d.status !== 'notPaid' && d.status !== 'overdue') return 0;
	return Math.max(0, (d.expectedCents ?? 0) - d.leftCents);
}

function rowOf(b: BillSummary): BillRow {
	const stopped = b.past && b.stoppedOn != null;
	return {
		id: b.id,
		name: b.name,
		dueOn: b.next?.dueOn ?? (b.past ? (b.stoppedOn ?? b.firstOn ?? null) : null),
		amountCents: (b.past ? b.lastPaidCents : b.next?.expectedCents) ?? b.expectedCents ?? null,
		currency: (b.past ? b.lastCurrency : b.next?.currency) ?? b.currency,
		predicted: b.next?.predicted ?? false,
		paidFrom: b.paidFromName ?? '',
		split: b.split ? splitText(b.split) : '',
		status: b.next?.status ?? (b.past && !stopped ? (b.lastStatus ?? null) : null),
		paidCents: b.next ? partPaid(b.next) : 0,
		overdueCount: b.overdueCount,
		stopped
	};
}

function byName(a: BillRow, b: BillRow): number {
	return a.name.localeCompare(b.name) || a.id - b.id;
}

/**
 * The list's rows. Current bills: overdue first, then by date, then by name,
 * and those with nothing due last. Past ones: the newest first.
 */
export function billRows(list: BillSummary[]): { current: BillRow[]; past: BillRow[] } {
	const late = (r: BillRow) => (r.overdueCount > 0 ? 0 : 1);
	const current = list
		.filter((b) => !b.past)
		.map(rowOf)
		.sort(
			(a, b) =>
				late(a) - late(b) || (a.dueOn ?? '9999').localeCompare(b.dueOn ?? '9999') || byName(a, b)
		);
	const past = list
		.filter((b) => b.past)
		.map(rowOf)
		.sort((a, b) => (b.dueOn ?? '').localeCompare(a.dueOn ?? '') || byName(a, b));
	return { current, past };
}

/** Whether the list's totals count the bill's own amounts: only US dollars are added up. */
function counts(b: BillSummary): boolean {
	return b.currency === 'USD';
}

/**
 * What is left to pay by the end of this month, what is overdue included. A bill in
 * another currency can have dollars left of a split that ended.
 */
export function leftToPayThisMonth(list: BillSummary[]): number {
	return list.reduce(
		(sum, b) => sum + (counts(b) ? b.leftThisMonthCents : 0) + (b.sharedLeftThisMonthCents ?? 0),
		0
	);
}

export function overdueTotal(list: BillSummary[]): number {
	return list.reduce(
		(sum, b) => sum + (counts(b) ? b.overdueCents : 0) + (b.sharedOverdueCents ?? 0),
		0
	);
}

/** What a total leaves out, by currency: "Plus 90 EUR". Undefined when it is nothing. */
export function otherCurrencies(
	list: BillSummary[],
	what: 'leftThisMonthCents' | 'overdueCents'
): string | undefined {
	const sums: Record<string, number> = {};
	for (const b of list)
		if (!counts(b) && b[what] > 0) sums[b.currency] = (sums[b.currency] ?? 0) + b[what];
	const parts = Object.keys(sums)
		.sort()
		.map((c) => formatMoney(sums[c]!, c));
	return parts.length > 0 ? `Plus ${parts.join(', ')}` : undefined;
}

/** "Household 50/50" */
export function splitText(s: Pick<BillSplit, 'groupName' | 'portions'>): string {
	return `${s.groupName} ${formatSplit(s.portions)}`;
}

function ordinal(n: number): string {
	const tens = n % 100;
	if (tens >= 11 && tens <= 13) return `${n}th`;
	return `${n}${{ 1: 'st', 2: 'nd', 3: 'rd' }[n % 10] ?? 'th'}`;
}

/** How a bill repeats: "Monthly on the 21st" or "Yearly on December 21". */
export function repeatLine(b: Pick<BillSummary, 'repeat' | 'firstOn'>): string | null {
	if (!b.repeat || !b.firstOn) return null;
	if (b.repeat === 'never') return 'Does not repeat';
	const day = Number(b.firstOn.slice(8, 10));
	if (b.repeat === 'yearly') return `Yearly on ${monthName(b.firstOn.slice(0, 7))} ${day}`;
	return `Monthly on the ${ordinal(day)}`;
}

export const statusWords: Record<BillStatus, string> = {
	notPaid: 'Not paid yet',
	overdue: 'Overdue',
	paid: 'Paid',
	handled: 'Paid another way'
};

/** A due date's status, with what was paid of it: "Overdue, $50 paid". */
export function statusText(status: BillStatus, paidCents: number, currency = 'USD'): string {
	const word = statusWords[status];
	return paidCents > 0 ? `${word}, ${formatMoney(paidCents, currency)} paid` : word;
}

/** Tells a bill's due dates apart: a card can have two on one day. */
export function dueId(d: Pick<BillDue, 'scheduledOn' | 'payoff' | 'promotionId'>): string {
	return [d.scheduledOn, d.payoff ? 'payoff' : '', d.promotionId ?? ''].join('-');
}

/** The due date an address names by its scheduledOn: the overdue one of two on one day. */
export function dueNamed(dues: BillDue[], scheduledOn: string): BillDue | null {
	const on = dues.filter((d) => d.scheduledOn === scheduledOn);
	return on.find((d) => d.status === 'overdue') ?? on[0] ?? null;
}

/** The unit in the box of an amount: "$", or another currency's code. */
export function moneyUnit(currency: string): string {
	return currency === 'USD' ? '$' : currency;
}

/** The newest due date that was paid, or null. */
export function lastPaid(dues: BillDue[]): BillDue | null {
	const paid = dues.filter((d) => d.status === 'paid' || d.status === 'handled');
	return paid[paid.length - 1] ?? null;
}

/** What was paid on a due date, or null while nothing is known. */
export function paidAmount(d: BillDue): number | null {
	if (d.actualCents != null) return d.actualCents;
	return d.status === 'paid' && d.expectedCents != null ? d.expectedCents : null;
}

/** The accounts a bill can be paid from: those the person can edit, and the one it has now. */
export function payingAccounts(
	accounts: Account[],
	mine: boolean,
	current: number | null
): Account[] {
	return accounts.filter(
		(a) =>
			a.id === current ||
			(a.rights !== 'view' &&
				!a.hidden &&
				(a.kind === 'checking' || a.kind === 'savings' || (!mine && a.kind === 'card')) &&
				(!mine || a.currency === 'USD'))
	);
}

/** The split part of a form. */
export type SplitFormState = {
	groupId: number | null;
	billTypeId: number | null;
	payerId: number | null;
	/** The bill has percentages of its own instead of the bill type's. */
	own: boolean;
	portions: PortionText[];
	/** The first due date it covers. Empty when the server is to choose it or keep it. */
	fromOn: string;
};

type Member = { id: number; name: string };

/** The split form for a group: its most used bill type, paid by the person themselves. */
export function newSplit(
	group: { id: number; members: Member[] },
	types: BillType[],
	meId: number | undefined,
	fromOn = ''
): SplitFormState {
	const type = activeTypes(types)[0];
	return {
		groupId: group.id,
		billTypeId: type?.id ?? null,
		payerId: (group.members.find((m) => m.id === meId) ?? group.members[0])?.id ?? null,
		own: false,
		portions: typePortions(type, group.members),
		fromOn
	};
}

/** The split form for the split a bill has. */
export function splitFormOf(
	s: BillSplit,
	group: { members: Member[] },
	types: BillType[]
): SplitFormState {
	const type = types.find((t) => t.id === s.billTypeId);
	return {
		groupId: s.groupId,
		billTypeId: s.billTypeId,
		payerId: s.payerId,
		own: splitChanged(s.portions, type),
		portions: portionTexts(s.portions, group.members),
		fromOn: ''
	};
}

/** Percentages as text, one for each member. */
export function portionTexts(
	portions: { personId: number; bp: number }[],
	members: { id: number }[]
): PortionText[] {
	return members.map((m) => {
		const bp = portions.find((p) => p.personId === m.id)?.bp ?? 0;
		return { personId: m.id, percent: formatBp(bp).slice(0, -1) };
	});
}

function portionErrors(portions: PortionText[]): Record<string, string> {
	const errors: Record<string, string> = {};
	for (const p of portions) {
		const r = parsePercent(p.percent);
		if ('error' in r) errors[`portion-${p.personId}`] = r.error;
	}
	if (Object.keys(errors).length === 0 && portionsTotal(portions) !== 10000)
		errors.portions = 'The percentages must add up to 100%.';
	return errors;
}

function portionsInput(portions: PortionText[]): { personId: number; bp: number }[] {
	return portions.map((p) => {
		const r = parsePercent(p.percent);
		return { personId: p.personId, bp: 'bp' in r ? r.bp : 0 };
	});
}

/** The split's problems, by field. split is for one whose group is not there to choose from. */
export function validateSplit(s: SplitFormState | null): Record<string, string> {
	if (!s) return { split: 'Choose the group.' };
	const errors: Record<string, string> = s.own ? portionErrors(s.portions) : {};
	if (s.groupId == null) errors.groupId = 'Choose the group.';
	if (s.billTypeId == null) errors.billTypeId = 'Choose a bill type.';
	if (s.payerId == null) errors.payerId = 'Choose who pays.';
	return errors;
}

export function toSplitInput(s: SplitFormState): BillSplitInput {
	return {
		groupId: s.groupId!,
		billTypeId: s.billTypeId!,
		payerId: s.payerId!,
		...(s.own ? { portions: portionsInput(s.portions) } : {}),
		...(s.fromOn ? { fromOn: s.fromOn } : {})
	};
}

export type BillFormState = {
	name: string;
	/** The amount as typed. */
	amount: string;
	/** YYYY-MM-DD. For a bill that repeats: its next due date. */
	date: string;
	repeat: Repeat;
	paidFromAccountId: number | null;
	/** A new bill only: its first due date is paid, with this actual amount. */
	paid: boolean;
	actual: string;
	/** A new bill only. Null until the group's choices are loaded. */
	splitOn: boolean;
	split: SplitFormState | null;
	today: string;
	/** The bill being changed as the form first showed it, or null for a new one. */
	was: { date: string; repeat: Repeat; firstOn: string; revision: number } | null;
};

/** The date the form shows for a bill: its next due date that is not overdue. */
function formDate(b: BillDetail, today: string): string {
	const next = b.dues.find((d) => d.status === 'notPaid' && d.scheduledOn >= today);
	const first = b.firstOn ?? b.next?.scheduledOn ?? today;
	return b.repeat === 'never' ? first : (next?.scheduledOn ?? first);
}

/** The form for a bill, or for a new one, which can start split. */
export function billForm(b: BillDetail | null, today: string, splitOn = false): BillFormState {
	if (!b) {
		return {
			name: '',
			amount: '',
			date: today,
			repeat: splitOn ? 'never' : 'monthly',
			paidFromAccountId: null,
			paid: false,
			actual: '',
			splitOn,
			split: null,
			today,
			was: null
		};
	}
	const date = formDate(b, today);
	const repeat = b.repeat ?? 'never';
	// A bill that was paid without an expected amount shows what was paid.
	const cents = b.expectedCents ?? lastPaid(b.dues)?.actualCents;
	return {
		name: b.name,
		amount: cents != null ? centsToInput(cents) : '',
		date,
		repeat,
		paidFromAccountId: b.paidFromAccountId ?? null,
		paid: false,
		actual: '',
		splitOn: false,
		split: null,
		today,
		was: { date, repeat, firstOn: b.firstOn ?? date, revision: b.revision }
	};
}

/**
 * The form after someone else changed the bill: what the person typed stays,
 * and the rest takes the new values. shown is the form as it opened.
 */
export function mergeBillForm(
	typed: BillFormState,
	shown: BillFormState,
	fresh: BillFormState
): BillFormState {
	const out = { ...fresh };
	if (typed.name !== shown.name) out.name = typed.name;
	if (typed.amount !== shown.amount) out.amount = typed.amount;
	if (typed.date !== shown.date) out.date = typed.date;
	if (typed.repeat !== shown.repeat) out.repeat = typed.repeat;
	if (typed.paidFromAccountId !== shown.paidFromAccountId)
		out.paidFromAccountId = typed.paidFromAccountId;
	return out;
}

/** The longest name the server takes. */
export const maxName = 80;

function dateError(date: string, today: string): string | null {
	if (!/^\d{4}-\d{2}-\d{2}$/.test(date)) return 'Enter the due date.';
	const { first, last } = dateWindow(today);
	if (date < first || date > last)
		return `The date must be from ${formatDate(first)} to ${formatDate(last)}.`;
	return null;
}

/**
 * The form's problems, by field: name, amount, date, paidFromAccountId, actual,
 * and the split's: split, groupId, billTypeId, payerId, portions and
 * portion-<personId>. Empty when the form can be sent.
 */
export function validateBill(f: BillFormState): Record<string, string> {
	const errors: Record<string, string> = {};
	const name = f.name.trim();
	if (name === '') errors.name = 'Enter a name.';
	else if ([...name].length > maxName) errors.name = `A name is 1 to ${maxName} characters.`;
	const amount = parseDollars(f.amount);
	if ('error' in amount) errors.amount = amount.error;
	if (f.date !== f.was?.date) {
		const text = dateError(f.date, f.today);
		if (text) errors.date = text;
	}
	if (f.paid) {
		const actual = parseDollars(f.actual);
		if ('error' in actual) errors.actual = actual.error;
	}
	if (f.splitOn) Object.assign(errors, validateSplit(f.split));
	return errors;
}

function cents(text: string): number {
	const r = parseDollars(text);
	return 'cents' in r ? r.cents : 0;
}

/** The request for a form that validateBill accepts. */
export function toBillInput(f: BillFormState): BillInput {
	// The bill repeats on the day of its first due date. The form shows a later
	// one, which counts only once the person changes the date or the repeat.
	const kept = f.was && f.date === f.was.date && f.repeat === f.was.repeat;
	return {
		name: f.name.trim(),
		expectedCents: cents(f.amount),
		firstOn: kept ? f.was!.firstOn : f.date,
		repeat: f.repeat,
		...(f.paidFromAccountId != null ? { paidFromAccountId: f.paidFromAccountId } : {}),
		...(f.paid && !f.was ? { actualCents: cents(f.actual) } : {}),
		...(f.splitOn && f.split && !f.was ? { split: toSplitInput(f.split) } : {}),
		...(f.was ? { revision: f.was.revision } : {})
	};
}

// The form field each field of a request has, where the names differ.
const formFields: Record<string, string> = {
	expectedCents: 'amount',
	actualCents: 'actual',
	firstOn: 'date',
	dueOn: 'date',
	scheduledOn: 'date'
};
const sameFields = new Set([
	'name',
	'repeat',
	'paidFromAccountId',
	'groupId',
	'billTypeId',
	'payerId',
	'portions',
	'fromOn',
	'comment'
]);

/** A 422's message on its form field, or on top when the form has no such field. */
export function billProblem(problem: {
	field?: string;
	detail?: string;
	title: string;
}): Record<string, string> {
	const field = problem.field?.replace(/^split\./, '') ?? '';
	const at = formFields[field] ?? (sameFields.has(field) ? field : 'top');
	return { [at]: problem.detail ?? problem.title };
}

/** The form for one due date. */
export type DueFormState = {
	date: string;
	amount: string;
	/** What was paid. Empty while it is not paid. */
	actual: string;
	comment: string;
	portions: PortionText[];
	today: string;
};

/**
 * members are the current ones of the entry's group. Someone in the split who
 * left keeps a row with their name from people, until a percentage is typed.
 */
export function dueForm(
	d: BillDue,
	members: { id: number }[],
	today: string,
	people: Member[] = []
): DueFormState {
	const left = (d.entry?.portions ?? []).filter(
		(p) => p.bp > 0 && !members.some((m) => m.id === p.personId)
	);
	const former = left.map((p) => ({
		personId: p.personId,
		percent: formatBp(p.bp).slice(0, -1),
		former: people.find((x) => x.id === p.personId)?.name ?? 'Someone'
	}));
	return {
		date: d.dueOn,
		amount: d.expectedCents != null ? centsToInput(d.expectedCents) : '',
		actual: d.actualCents != null ? centsToInput(d.actualCents) : '',
		comment: d.comment,
		portions: d.entry ? [...portionTexts(d.entry.portions, members), ...former] : [],
		today
	};
}

export function validateDue(f: DueFormState, was: DueFormState): Record<string, string> {
	const errors: Record<string, string> = {};
	if (f.date !== was.date) {
		const text = dateError(f.date, f.today);
		if (text) errors.date = text;
	}
	if (f.amount !== was.amount) {
		const r = parseDollars(f.amount);
		if ('error' in r) errors.amount = r.error;
	}
	if (f.actual !== was.actual && f.actual.trim() !== '') {
		const r = parseDollars(f.actual);
		if ('error' in r) errors.actual = r.error;
	}
	if ([...f.comment.trim()].length > maxComment)
		errors.comment = `A comment is at most ${maxComment} characters.`;
	if (portionsChanged(f, was)) Object.assign(errors, portionErrors(f.portions));
	return errors;
}

function portionsChanged(f: DueFormState, was: DueFormState): boolean {
	if (f.portions.length !== was.portions.length) return true;
	return f.portions.some((p, i) => p.percent.trim() !== was.portions[i]?.percent);
}

/** The rows without anyone who left: a new split is only for current members. */
export function currentPortions(portions: PortionText[]): PortionText[] {
	return portions.filter((p) => !p.former);
}

/** Only what the person changed, so nothing else of the due date moves. */
export function toDueInput(f: DueFormState, was: DueFormState): BillDueInput {
	const out: BillDueInput = {};
	if (f.date !== was.date) out.dueOn = f.date;
	if (f.amount !== was.amount) out.expectedCents = cents(f.amount);
	if (f.actual !== was.actual) {
		if (f.actual.trim() === '') out.clearActual = true;
		else out.actualCents = cents(f.actual);
	}
	if (f.comment.trim() !== was.comment) out.comment = f.comment.trim();
	if (portionsChanged(f, was)) out.portions = portionsInput(f.portions);
	return out;
}

/**
 * Whether to offer the amount a person typed as the bill's expected amount from
 * now on: on a bill that repeats and that they can change. A split bill asks at
 * any difference. A private one asks when it is over 1%.
 */
export function offersAmount(b: BillDetail, actualCents: number | undefined): boolean {
	if (!b.can.change || !b.repeat || b.repeat === 'never') return false;
	if (actualCents == null || b.expectedCents == null) return false;
	const off = Math.abs(actualCents - b.expectedCents);
	return b.split ? off > 0 : off * 100 > b.expectedCents;
}
