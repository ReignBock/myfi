// The Bills screens: the list's rows and totals, the words of a bill, and the
// forms that add or change a bill, its split and one due date. Rights and
// states come from the server's answer. Amounts stay text until they are parsed.

import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';
import { centsToInput, formatSplit, parseDollars } from './money.ts';
import { monthName, nextMonth, previousMonth } from './months.ts';
import { formatMoney, overdueText } from './overview.ts';
import {
	activeTypes,
	entrySplit,
	entrySplitErrors,
	entrySplitInput,
	portionErrors,
	portionsInput,
	portionTexts,
	splitChanged,
	typePortions,
	type EntrySplitState,
	type PortionText
} from './portions.ts';

type Schemas = components['schemas'];
export type BillSummary = Schemas['BillSummary'];
export type BillDetail = Schemas['BillDetail'];
export type BillDue = Schemas['BillDue'];
export type BillSplit = Schemas['BillSplit'];
export type PaidMonth = Schemas['PaidMonth'];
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
	/** Null when nothing is due. */
	dueOn: string | null;
	/** What the due date expects, else what the bill does. */
	amountCents: number | null;
	currency: string;
	/** myFi predicts the amount. */
	predicted: boolean;
	paidFrom: string;
	split: string;
	/** Null when nothing is due. */
	status: BillStatus | null;
	/** The oldest due date that a card's overdue one holds. */
	overdueSince?: string;
	/** What was paid of an unpaid due date. */
	paidCents: number;
	overdueCount: number;
};

/** What was paid of a due date that is not paid in full. */
export function partPaid(d: Pick<BillDue, 'status' | 'expectedCents' | 'leftCents'>): number {
	if (d.status !== 'notPaid' && d.status !== 'overdue') return 0;
	return Math.max(0, (d.expectedCents ?? 0) - d.leftCents);
}

function rowOf(b: BillSummary): BillRow {
	return {
		id: b.id,
		name: b.name,
		dueOn: b.next?.dueOn ?? null,
		amountCents: b.next?.expectedCents ?? b.expectedCents ?? null,
		currency: b.next?.currency ?? b.currency,
		predicted: b.next?.predicted ?? false,
		paidFrom: b.paidFromName ?? '',
		split: b.split ? splitText(b.split) : '',
		status: b.next?.status ?? null,
		overdueSince: b.next?.overdueSince,
		paidCents: b.next ? partPaid(b.next) : 0,
		overdueCount: b.overdueCount
	};
}

/**
 * The rows of Upcoming, without the bills that have nothing left to pay for good: overdue
 * first, then by date, then by name, and those with nothing due last.
 */
export function billRows(list: BillSummary[]): BillRow[] {
	const late = (r: BillRow) => (r.overdueCount > 0 ? 0 : 1);
	return list
		.filter((b) => b.place === 'upcoming')
		.map(rowOf)
		.sort(
			(a, b) =>
				late(a) - late(b) ||
				(a.dueOn ?? '9999').localeCompare(b.dueOn ?? '9999') ||
				a.name.localeCompare(b.name) ||
				a.id - b.id
		);
}

/** A bill in a list of the menu, with the day it stopped or was last due. */
export type MenuBill = { id: number; name: string; on: string };

function menuBills(list: BillSummary[], day: (b: BillSummary) => string | undefined): MenuBill[] {
	return list
		.flatMap((b) => {
			const on = day(b);
			return on ? [{ id: b.id, name: b.name, on }] : [];
		})
		.sort((a, b) => b.on.localeCompare(a.on) || a.name.localeCompare(b.name) || a.id - b.id);
}

/** The stopped bills with the day each stopped, the newest first. */
export function stoppedBills(list: BillSummary[]): MenuBill[] {
	return menuBills(list, (b) => b.stoppedOn);
}

/** The bills due before the months Paid has, with their last due date, the newest first. */
export function olderBills(list: BillSummary[]): MenuBill[] {
	return menuBills(list, (b) => b.lastDueOn);
}

/** What the Paid view's arrows open from month: each the nearest month in first to last. */
export function paidSteps(
	month: string,
	first: string,
	last: string
): { earlier?: string; later?: string } {
	const before = previousMonth(month);
	const after = nextMonth(month);
	return {
		earlier: month > first ? (before > last ? last : before) : undefined,
		later: month < last ? (after < first ? first : after) : undefined
	};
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
	return plusCurrencies(
		Object.keys(sums)
			.sort()
			.map((currency) => ({ currency, totalCents: sums[currency]! }))
	);
}

/** What a total in dollars leaves out: "Plus 90 EUR". Undefined when it is nothing. */
export function plusCurrencies(
	totals: { currency: string; totalCents: number }[]
): string | undefined {
	if (totals.length === 0) return undefined;
	return `Plus ${totals.map((t) => formatMoney(t.totalCents, t.currency)).join(', ')}`;
}

/** "Household 50/50", or "50/50" without the name of the group. */
export function splitText(s: { groupName?: string; portions: BillSplit['portions'] }): string {
	return [s.groupName, formatSplit(s.portions)].filter(Boolean).join(' ');
}

function ordinal(n: number): string {
	const tens = n % 100;
	if (tens >= 11 && tens <= 13) return `${n}th`;
	return `${n}${{ 1: 'st', 2: 'nd', 3: 'rd' }[n % 10] ?? 'th'}`;
}

/** How a bill repeats: "Monthly on the 21st" or "Yearly on December 21". */
export function repeatLine(b: Pick<BillSummary, 'repeat' | 'firstOn' | 'dueDay'>): string | null {
	if (!b.repeat || !b.firstOn) return null;
	if (b.repeat === 'never') return 'Does not repeat';
	const day = Number(b.firstOn.slice(8, 10));
	if (b.repeat === 'yearly') return `Yearly on ${monthName(b.firstOn.slice(0, 7))} ${day}`;
	return `Monthly on the ${ordinal(b.dueDay ?? day)}`;
}

export const statusWords: Record<BillStatus, string> = {
	notPaid: 'Not paid yet',
	overdue: 'Overdue',
	paid: 'Paid',
	handled: 'Paid another way'
};

/** A due date's status, with what was paid of it: "Overdue, $50 paid". */
export function statusText(
	status: BillStatus,
	paidCents: number,
	currency: string,
	overdueSince?: string
): string {
	const word = status === 'overdue' ? overdueText(overdueSince) : statusWords[status];
	return paidCents > 0 ? `${word}, ${formatMoney(paidCents, currency)} paid` : word;
}

/** Tells a bill's due dates apart: a card can have several rows on one day. */
export function dueId(
	d: Pick<BillDue, 'scheduledOn' | 'payoff' | 'promotionId' | 'paymentNumber'>
): string {
	return [d.scheduledOn, d.payoff ? 'payoff' : '', d.promotionId ?? '', d.paymentNumber ?? ''].join(
		'-'
	);
}

/** What a row says under its date or name: a payoff, or a payment for no due date. */
export function dueNote(d: Pick<BillDue, 'payoff' | 'promotionName' | 'paymentNumber'>): string {
	if (d.payoff) return `Payoff${d.promotionName ? ` of ${d.promotionName}` : ''}`;
	return d.paymentNumber ? 'Paid on this day' : '';
}

/**
 * The due date an address names by its scheduledOn: the overdue one of two on one day.
 * payment names a card payment of that day that counts toward no due date.
 */
export function dueNamed(
	dues: BillDue[],
	scheduledOn: string,
	payment: number | null = null
): BillDue | null {
	const on = dues.filter((d) => d.scheduledOn === scheduledOn);
	const named = payment && on.find((d) => d.paymentNumber === payment);
	if (named) return named;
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

/** What a new split from the due date fromOn on tells the group of the comments there. */
export function commentsShared(dues: BillDue[], fromOn: string): string | undefined {
	const on = dues.filter((d) => d.comment && d.scheduledOn >= fromOn);
	if (on.length === 0) return undefined;
	return on.length === 1
		? `The group will see the comment on ${formatDate(on[0]!.dueOn)}.`
		: `The group will see the comments on ${on.length} due dates.`;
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
	// A bill that was paid without an expected amount shows what was paid in its currency.
	const paid = lastPaid(b.dues.filter((d) => d.currency === b.currency));
	const cents = b.expectedCents ?? paid?.actualCents;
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

/** The name a split or a bill of a transaction starts with. */
export function transactionName(description: string): string {
	return [...description.trim()].slice(0, maxName).join('').trim();
}

/** The form for a new bill that a transaction pays first. */
export function billOfTransaction(
	t: { accountId: number; amountCents: number; postedOn: string; description: string },
	today: string
): BillFormState {
	return {
		...billForm(null, today),
		name: transactionName(t.description),
		amount: centsToInput(Math.abs(t.amountCents)),
		date: t.postedOn,
		paidFromAccountId: t.accountId
	};
}

/** The amounts of a form in one currency, as typed. */
export type Sum = Pick<BillFormState, 'amount' | 'actual'>;
/**
 * The amounts of a form by currency. One never goes to another currency, and each
 * is there again when its currency is.
 */
export type Sums = Record<string, Sum>;
export type BillFields = Omit<BillFormState, keyof Sum>;

/**
 * The amounts after someone else changed the bill: those that the person typed, and
 * the new ones. shown is what the form opened with.
 */
export function mergeSums(typed: Sums, shown: Sums, fresh: Sums): Sums {
	const kept = Object.entries(typed).filter(([c, s]) => s.amount !== (shown[c]?.amount ?? ''));
	return { ...fresh, ...Object.fromEntries(kept) };
}

/**
 * The other fields after someone else changed the bill: what the person typed stays,
 * and the rest takes the new values. shown is the form as it opened.
 */
export function mergeBillForm(typed: BillFields, shown: BillFields, fresh: BillFields): BillFields {
	const out = { ...fresh };
	if (typed.name !== shown.name) out.name = typed.name;
	if (typed.date !== shown.date) out.date = typed.date;
	if (typed.repeat !== shown.repeat) out.repeat = typed.repeat;
	if (typed.paidFromAccountId !== shown.paidFromAccountId)
		out.paidFromAccountId = typed.paidFromAccountId;
	return out;
}

/** The longest name and comment the server takes. */
export const maxName = 80;
export const maxComment = 500;

// Adds months to a YYYY-MM-DD date the way Go's AddDate does: a day past the
// end of the month rolls into the next one.
function addMonths(date: string, months: number): string {
	const [y, m, d] = date.split('-').map(Number) as [number, number, number];
	return new Date(Date.UTC(y, m - 1 + months, d)).toISOString().slice(0, 10);
}

/** The dates a bill may take: 24 months before today to 12 months after. */
export function dateWindow(today: string): { first: string; last: string } {
	return { first: addMonths(today, -24), last: addMonths(today, 12) };
}

/** What is wrong with a due date, or null. */
export function dateError(date: string, today: string): string | null {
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

/** The cents of an amount that was checked. */
export function cents(text: string): number {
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

/** The form for one due date. Its split is empty when no group splits it. */
export type DueFormState = EntrySplitState & {
	date: string;
	amount: string;
	/** What was paid. Empty while it is not paid. */
	actual: string;
	comment: string;
	today: string;
};

/** members are the current ones of the entry's group. */
export function dueForm(
	d: BillDue,
	members: { id: number }[],
	today: string,
	people: Member[] = []
): DueFormState {
	return {
		...entrySplit(d.entry, members, people),
		date: d.dueOn,
		amount: d.expectedCents != null ? centsToInput(d.expectedCents) : '',
		actual: d.actualCents != null ? centsToInput(d.actualCents) : '',
		comment: d.comment,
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
	return { ...errors, ...entrySplitErrors(f, was) };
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
	return { ...out, ...entrySplitInput(f, was) };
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
