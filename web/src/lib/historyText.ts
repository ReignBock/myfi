// Plain words for the change history. A history entry holds the record before
// and after a change, as the server stored it. Amounts are integer cents and
// go through formatCents only. Anything unexpected in a record reads as a
// generic change and never throws.
import type { components } from './api/schema';
import { formatBp, formatCents } from './money.ts';
import { isMonth, monthLabel } from './months.ts';
import { balanceText, kindLabel } from './overview.ts';
import { scheduleText } from './financeDayScreen.ts';
import { formatDate } from './dates.svelte.ts';
import { exactDollars } from './expectedMatch.ts';
import { formatApy } from './savings.ts';

export type HistoryEntry = components['schemas']['HistoryEntry'];
export type AccountHistoryEntry = components['schemas']['AccountHistoryEntry'];
type Kind = components['schemas']['AccountKind'];
type PaySchedule = components['schemas']['PaySchedule'];

type Rec = Record<string, unknown>;
type Portion = { personId: number; bp: number };

function isRec(v: unknown): v is Rec {
	return typeof v === 'object' && v !== null && !Array.isArray(v);
}

function isInt(v: unknown): v is number {
	return Number.isSafeInteger(v);
}

function nameOf(names: ReadonlyMap<number, string>, id: unknown): string {
	return (isInt(id) && names.get(id)) || 'Someone';
}

/** A person's name, with "(AI)" after it when an AI client made the change. */
function marked(name: string, viaAi: boolean): string {
	return viaAi ? `${name} (AI)` : name;
}

function actorName(e: HistoryEntry, names: Map<number, string>): string {
	if (e.actor == null) return 'Recurring bill';
	return marked(names.get(e.actor.id) || e.actor.name || 'Someone', e.viaAi);
}

/** "1", "1 and 15", "1, 15 and 28". */
function listText(items: string[]): string {
	if (items.length <= 1) return items.join('');
	return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

function nonEmpty(v: unknown): string | null {
	return typeof v === 'string' && v !== '' ? v : null;
}

function monthText(v: unknown): string | null {
	return typeof v === 'string' && isMonth(v) ? monthLabel(v) : null;
}

const dayPattern = /^(\d{4})-(\d{2})-(\d{2})$/;

/** A date in the person's format, or null when d is not a date. */
function dateText(d: unknown): string | null {
	if (typeof d !== 'string') return null;
	const m = dayPattern.exec(d);
	if (!m || !isMonth(`${m[1]}-${m[2]}`)) return null;
	return formatDate(d);
}

function money(v: unknown): string | null {
	return isInt(v) ? formatCents(v) : null;
}

function portionsOf(v: unknown): Portion[] | null {
	if (!Array.isArray(v)) return null;
	const out: Portion[] = [];
	for (const p of v) {
		if (!isRec(p) || !isInt(p.personId) || !isInt(p.bp)) return null;
		out.push({ personId: p.personId, bp: p.bp });
	}
	return out;
}

function splitText(v: unknown, names: Map<number, string>): string | null {
	const list = portionsOf(v);
	if (!list) return null;
	const shown = list.filter((p) => p.bp > 0);
	if (shown.length === 0) return 'nobody';
	return shown.map((p) => `${nameOf(names, p.personId)} ${formatBp(p.bp)}`).join(', ');
}

function sameSplit(a: unknown, b: unknown): boolean {
	const key = (v: unknown) =>
		(portionsOf(v) ?? [])
			.filter((p) => p.bp > 0)
			.map((p) => `${p.personId}:${p.bp}`)
			.sort()
			.join(',');
	return key(a) === key(b);
}

/** One line for a field: "Amount $180 to $212", "Amount set to $212", "Amount $180 removed". */
function line(label: string, from: string | null, to: string | null): string {
	if (from === null && to === null) return `${label} changed`;
	if (from === null) return `${label} set to ${to}`;
	if (to === null) return `${label} ${from} removed`;
	return `${label} ${from} to ${to}`;
}

function quoted(v: unknown): string | null {
	return typeof v === 'string' && v !== '' ? `"${v}"` : null;
}

/** A savings rate in basis points: 410 becomes "4.10%". */
function apy(v: unknown): string | null {
	return isInt(v) && v >= 0 && v <= 10000 ? formatApy(v) : null;
}

/** "a $500.00 transaction", from an interest mark record. */
function markedRow(r: Rec | null): string | null {
	return r && isInt(r.amountCents) ? `a ${exactDollars(r.amountCents)} transaction` : null;
}

// The fields of a bill record that history explains, in the order shown.
// Each gives the line for a change of its field.
type Field = (
	a: unknown,
	b: unknown,
	names: Map<number, string>,
	types: Map<number, string>
) => string;

const fields: [string, Field][] = [
	['actualCents', (a, b) => line('Amount', money(a), money(b))],
	['expectedCents', (a, b) => line('Expected amount', money(a), money(b))],
	[
		'payee',
		(a, b) => line('Payee', typeof a === 'string' ? a : null, typeof b === 'string' ? b : null)
	],
	[
		'billTypeId',
		(a, b, _n, types) => {
			const from = isInt(a) ? types.get(a) : undefined;
			const to = isInt(b) ? types.get(b) : undefined;
			return from && to ? `Type ${from} to ${to}` : 'Type changed';
		}
	],
	['payerId', (a, b, names) => `Paid by ${nameOf(names, a)} to ${nameOf(names, b)}`],
	['date', (a, b) => line('Date', dateText(a), dateText(b))],
	[
		'month',
		(a, b) =>
			line(
				'Month',
				isMonth(a as string) ? monthLabel(a as string) : null,
				isMonth(b as string) ? monthLabel(b as string) : null
			)
	],
	['comment', (a, b) => line('Comment', quoted(a), quoted(b))],
	['portions', (a, b, names) => line('Split', splitText(a, names), splitText(b, names))]
];

// Fields that change with no meaning to a person, or never change.
const quiet = new Set(['id', 'recurringBillId']);

function same(key: string, a: unknown, b: unknown): boolean {
	if (key === 'portions') return sameSplit(a, b);
	return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}

function billChanges(
	before: Rec,
	after: Rec,
	names: Map<number, string>,
	types: Map<number, string>
): string[] {
	const out: string[] = [];
	for (const [key, describe] of fields) {
		if (!same(key, before[key], after[key])) {
			out.push(describe(before[key], after[key], names, types));
		}
	}
	const known = new Set([...fields.map(([k]) => k), ...quiet]);
	const keys = new Set([...Object.keys(before), ...Object.keys(after)]);
	if ([...keys].some((k) => !known.has(k) && !same(k, before[k], after[k]))) {
		out.push('Other details changed');
	}
	return out;
}

/** A short summary of one bill record, for an added or deleted bill. */
function billSummary(r: Rec, names: Map<number, string>): string[] {
	const out: string[] = [];
	const actual = money(r.actualCents);
	const expected = money(r.expectedCents);
	if (actual) out.push(`Amount ${actual}`);
	else if (expected) out.push(`Expected ${expected}`);
	if (isInt(r.payerId)) out.push(`Paid by ${nameOf(names, r.payerId)}`);
	const split = splitText(r.portions, names);
	if (split) out.push(`Split ${split}`);
	return out;
}

/** The lines of a bill type record. A created type shows only its split. */
function billTypeChanges(before: Rec | null, after: Rec, names: Map<number, string>): string[] {
	const out: string[] = [];
	if (before && !same('name', before.name, after.name)) {
		out.push(line('Name', quoted(before.name), quoted(after.name)));
	}
	if (!before || !sameSplit(before.portions, after.portions)) {
		out.push(
			line(
				'Default split',
				before ? splitText(before.portions, names) : null,
				splitText(after.portions, names)
			)
		);
	}
	return out;
}

const recurringFields: [
	string,
	string,
	(v: unknown, names: Map<number, string>) => string | null
][] = [
	['payee', 'Payee', nonEmpty],
	['expectedCents', 'Expected amount', money],
	['payerId', 'Paid by', (v, names) => (isInt(v) ? nameOf(names, v) : null)],
	['dayOfMonth', 'Day of the month', (v) => (isInt(v) ? String(v) : null)],
	['startMonth', 'Starts', monthText]
];

/** The lines of a recurring bill record. A created one lists its fields. */
function recurringChanges(before: Rec | null, after: Rec, names: Map<number, string>): string[] {
	const out: string[] = [];
	for (const [key, label, read] of recurringFields) {
		if (before && same(key, before[key], after[key])) continue;
		if (!before && key === 'payee') continue;
		out.push(line(label, before ? read(before[key], names) : null, read(after[key], names)));
	}
	return out;
}

function transfers(r: unknown, names: Map<number, string>): string[] {
	if (!isRec(r) || !Array.isArray(r.transfers)) return [];
	const list = r.transfers.filter(
		(t): t is Rec => isRec(t) && isInt(t.cents) && isInt(t.fromPersonId) && isInt(t.toPersonId)
	);
	if (list.length === 0) return ['Nobody owed anything.'];
	return list.map(
		(t) =>
			`${nameOf(names, t.fromPersonId)} paid ${nameOf(names, t.toPersonId)} ${formatCents(t.cents as number)}`
	);
}

/**
 * The title and the field-by-field changes of one history entry, such as
 * "Casey changed Electric" with "Amount $180 to $212". names maps person IDs
 * to names; types maps bill type IDs to names. A missing name reads "Someone".
 */
export function historyText(
	e: HistoryEntry,
	names: Map<number, string>,
	types: Map<number, string> = new Map()
): { title: string; changes: string[] } {
	const who = actorName(e, names);
	const generic = { title: `${who} made a change`, changes: [] };
	const month = isMonth(e.month) ? monthLabel(e.month) : 'a month';
	const before = isRec(e.before) ? e.before : null;
	const after = isRec(e.after) ? e.after : null;
	const payee = (r: Rec | null) => (r && typeof r.payee === 'string' && r.payee ? r.payee : null);

	switch (e.kind) {
		case 'bill.created': {
			const p = payee(after);
			if (!after || !p) return generic;
			return { title: `${who} added ${p}`, changes: billSummary(after, names) };
		}
		case 'bill.deleted': {
			const p = payee(before);
			if (!before || !p) return generic;
			return { title: `${who} deleted ${p}`, changes: billSummary(before, names) };
		}
		case 'bill.updated': {
			const p = payee(after);
			if (!before || !after || !p) return generic;
			return { title: `${who} changed ${p}`, changes: billChanges(before, after, names, types) };
		}
		case 'month.settled':
			return { title: `${who} settled ${month}`, changes: transfers(after, names) };
		case 'month.reopened':
			return { title: `${who} reopened ${month}`, changes: [] };
		case 'group.created': {
			const name = nonEmpty(after?.name);
			if (!name) return generic;
			return { title: `${who} created the group ${name}`, changes: [] };
		}
		case 'group.renamed': {
			const from = nonEmpty(before?.name);
			const to = nonEmpty(after?.name);
			if (!from || !to) return generic;
			return { title: `${who} renamed the group from ${from} to ${to}`, changes: [] };
		}
		case 'member.added': {
			const name = nonEmpty(after?.name);
			if (!name) return generic;
			return { title: `${who} added ${name} to the group`, changes: [] };
		}
		case 'member.removed': {
			const name = nonEmpty(before?.name);
			if (!name) return generic;
			return { title: `${who} removed ${name} from the group`, changes: [] };
		}
		case 'billtype.created': {
			const name = nonEmpty(after?.name);
			if (!after || !name) return generic;
			return {
				title: `${who} added the bill type ${name}`,
				changes: billTypeChanges(null, after, names)
			};
		}
		case 'billtype.updated': {
			const name = nonEmpty(after?.name);
			if (!before || !after || !name) return generic;
			return {
				title: `${who} changed the bill type ${name}`,
				changes: billTypeChanges(before, after, names)
			};
		}
		case 'billtype.archived': {
			const name = nonEmpty(before?.name) ?? nonEmpty(after?.name);
			if (!name) return generic;
			return { title: `${who} archived the bill type ${name}`, changes: [] };
		}
		case 'recurring.created': {
			const p = payee(after);
			if (!after || !p) return generic;
			return {
				title: `${who} added the recurring bill ${p}`,
				changes: recurringChanges(null, after, names)
			};
		}
		case 'recurring.updated': {
			const p = payee(after);
			if (!before || !after || !p) return generic;
			return {
				title: `${who} changed the recurring bill ${p}`,
				changes: recurringChanges(before, after, names)
			};
		}
		case 'recurring.stopped': {
			const p = payee(before) ?? payee(after);
			if (!p) return generic;
			return { title: `${who} stopped the recurring bill ${p}`, changes: [] };
		}
		case 'autoconfirm.set': {
			const p = nonEmpty(after?.payee);
			if (typeof after?.on !== 'boolean' || !p) return generic;
			return {
				title: `${who} turned auto-confirm ${after.on ? 'on' : 'off'} for ${p}`,
				changes: []
			};
		}
		default:
			return generic;
	}
}

function isBillChange(e: HistoryEntry): boolean {
	return typeof e.kind === 'string' && e.kind.startsWith('bill.') && e.kind !== 'bill.deleted';
}

/** The month a bill entry leaves its bill in, or null. */
function entryMonth(e: HistoryEntry): string | null {
	const recMonth = isRec(e.after) ? e.after.month : undefined;
	const month = typeof recMonth === 'string' && isMonth(recMonth) ? recMonth : e.month;
	return isMonth(month) ? month : null;
}

/**
 * The newest month seen for each bill among entries listed newest first.
 * Settling moves overdue bills to a later month, so older entries of a bill
 * name a month the bill has left.
 */
export function latestBillMonths(entries: HistoryEntry[]): Map<number, string> {
	const out = new Map<number, string>();
	for (const e of entries) {
		if (e.billId == null || out.has(e.billId) || !isBillChange(e)) continue;
		const month = entryMonth(e);
		if (month) out.set(e.billId, month);
	}
	return out;
}

/**
 * Where an entry's bill can be opened: its ID and month. Null for a month
 * change, a deleted bill, or a bill deleted later (deleted). A bill in a
 * settled month links too: its page shows it read-only. The month is the
 * bill's newest one in latest (from latestBillMonths), else the entry's own.
 */
export function billLink(
	e: HistoryEntry,
	deleted: Set<number>,
	latest: Map<number, string> = new Map()
): { billId: number; month: string } | null {
	if (!isBillChange(e)) return null;
	if (e.billId == null || deleted.has(e.billId)) return null;
	const month = latest.get(e.billId) ?? entryMonth(e);
	if (!month) return null;
	return { billId: e.billId, month };
}

const kinds = new Set<string>(['checking', 'savings', 'card', 'loan', 'promotion']);

function kindText(v: unknown): string | null {
	return typeof v === 'string' && kinds.has(v) ? kindLabel(v as Kind) : null;
}

function rate(v: unknown): string | null {
	return isInt(v) ? formatBp(v) : null;
}

function plain(v: unknown): string | null {
	return isInt(v) ? String(v) : typeof v === 'string' && v !== '' ? v : null;
}

function rightsText(v: unknown): string | null {
	if (v === 'view') return 'View';
	if (v === 'edit') return 'Edit';
	return null;
}

// How a card is paid, as the record names it. The default is left out.
function cardPayment(v: unknown): string | null {
	if (v === 'finance_day') return 'in full every finance day';
	if (v === 'amount') return 'a set amount each month';
	return null;
}

// The fields of an account's details record, in the order the form asks for
// them, each with its label and how its value reads.
const detailFields: [string, string, (v: unknown) => string | null][] = [
	['dueDay', 'Due day', plain],
	['rateBp', 'Interest rate', rate],
	['minPaymentCents', 'Minimum payment', money],
	['minPaymentBp', 'Minimum payment', rate],
	['minPaymentFloorCents', 'Minimum payment at least', money],
	['cardPayment', 'How you pay it', cardPayment],
	['paymentCents', 'Payment', money],
	['termMonths', 'Term in months', plain],
	['payoffOn', 'Paid off by', dateText],
	['promoEndOn', 'Promotion ends', dateText],
	['postPromoRateBp', 'Rate after the promotion', rate],
	// The record holds an account ID, which may name an account the reader
	// cannot see, so the line never names it.
	['paidFromAccountId', 'Paying account', () => null]
];

/** How an expected transaction repeats, or null for none. */
function repeatText(v: unknown): string | null {
	if (v === 'monthly') return 'every month';
	if (v === 'yearly') return 'every year';
	return null;
}

function detailChanges(before: Rec, after: Rec): string[] {
	const out: string[] = [];
	for (const [key, label, read] of detailFields) {
		if (!same(key, before[key], after[key]))
			out.push(line(label, read(before[key]), read(after[key])));
	}
	return out;
}

const schedules = new Set(['weekly', 'biweekly', 'semimonthly', 'monthly']);

/** A pay record as the server stores it, or null when it is not one. */
function payOf(r: Rec | null): {
	name: string;
	amountCents: number;
	accountId: number;
	schedule: PaySchedule;
	day1?: number;
	day2?: number;
	startOn: string;
	stoppedOn?: string;
} | null {
	if (
		!r ||
		typeof r.name !== 'string' ||
		!isInt(r.amountCents) ||
		!isInt(r.accountId) ||
		typeof r.schedule !== 'string' ||
		!schedules.has(r.schedule) ||
		dateText(r.startOn) === null
	) {
		return null;
	}
	return {
		name: r.name,
		amountCents: r.amountCents,
		accountId: r.accountId,
		schedule: r.schedule as PaySchedule,
		day1: isInt(r.day1) ? r.day1 : undefined,
		day2: isInt(r.day2) ? r.day2 : undefined,
		startOn: r.startOn as string,
		stoppedOn: dateText(r.stoppedOn) !== null ? (r.stoppedOn as string) : undefined
	};
}

/**
 * The lines of a budget panel record: budget.amount, budget.default,
 * pay.added, pay.updated, pay.removed, pay.missed and recurring.paidfrom. accounts maps
 * the account IDs the reader can see to names; any other account reads
 * "another account". null means a malformed record.
 */
function budgetText(
	action: string,
	who: string,
	before: Rec | null,
	after: Rec | null,
	accounts: ReadonlyMap<number, string>
): { title: string; changes: string[] } | null {
	const account = (v: unknown) => (isInt(v) ? (accounts.get(v) ?? 'another account') : null);
	switch (action) {
		case 'budget.amount': {
			const to = money(after?.amountCents);
			if (!to) return null;
			const changes = [line('Spending Budget', money(before?.amountCents), to)];
			const from = dateText(after?.fromOn);
			if (from) changes.push(`From ${from}`);
			return { title: `${who} changed the Spending Budget`, changes };
		}
		case 'budget.default': {
			if (!after || !('defaultAccountId' in after)) return null;
			return {
				title: `${who} changed the default paying account`,
				changes: [
					line(
						'Default paying account',
						account(before?.defaultAccountId),
						account(after.defaultAccountId)
					)
				]
			};
		}
		case 'pay.added': {
			const p = payOf(after);
			if (!p) return null;
			return {
				title: `${who} added pay "${p.name}"`,
				changes: [
					`Each payment ${formatCents(p.amountCents)}`,
					scheduleText(p),
					`Arrives in ${account(p.accountId)}`
				]
			};
		}
		case 'pay.updated': {
			const b = payOf(before);
			const a = payOf(after);
			if (!b || !a) return null;
			const changes: string[] = [];
			if (b.name !== a.name) changes.push(line('Name', quoted(b.name), quoted(a.name)));
			if (b.amountCents !== a.amountCents) {
				changes.push(line('Each payment', money(b.amountCents), money(a.amountCents)));
			}
			if (scheduleText(b) !== scheduleText(a)) {
				changes.push(line('Schedule', scheduleText(b), scheduleText(a)));
			}
			if (b.accountId !== a.accountId) {
				changes.push(line('Arrives in', account(b.accountId), account(a.accountId)));
			}
			return { title: `${who} changed pay "${a.name}"`, changes };
		}
		case 'pay.removed': {
			const p = payOf(before);
			if (!p) return null;
			return { title: `${who} removed pay "${p.name}"`, changes: [] };
		}
		case 'pay.missed': {
			const on = dateText(after?.payOn);
			if (typeof after?.name !== 'string' || !on) return null;
			return { title: `${who} said pay "${after.name}" of ${on} is not coming`, changes: [] };
		}
		case 'recurring.paidfrom': {
			const from = account(before?.accountId);
			const to = account(after?.accountId);
			if (!from && !to) return null;
			return {
				title: `${who} chose the account a recurring bill is paid from`,
				changes: [line('Paid from', from, to)]
			};
		}
		default:
			return null;
	}
}

const linkTitles: Record<string, [string, string]> = {
	bill: ['linked a transaction to a bill', 'unlinked a transaction from a bill'],
	payment: ['linked a payment', 'unlinked a payment'],
	transfer: ['linked a transfer', 'unlinked a transfer'],
	expected: [
		'matched a transaction to an expected transaction',
		'undid a link to an expected transaction'
	],
	pay: ['linked a deposit to pay', 'undid a link between a deposit and pay']
};

/**
 * The title and changes of one entry of an account's history, such as
 * "Jordan changed the details" with "Due day 10 to 12". names maps person
 * IDs to names; a missing name reads "Someone". kind is the account's kind:
 * a card, loan or promotion balance reads as owed. A change no person made
 * came from the bank sync, or for a match, from myFi. accounts maps the
 * account IDs the reader can see to names, for a budget panel's records; any
 * other account reads "another account". Anything unexpected reads as a
 * generic change.
 */
export function accountHistoryText(
	e: AccountHistoryEntry,
	names: ReadonlyMap<number, string>,
	kind: Kind,
	currency = 'USD',
	accounts: ReadonlyMap<number, string> = new Map()
): { title: string; changes: string[] } {
	const who =
		e.actor == null
			? 'Bank sync'
			: marked(names.get(e.actor.id) || e.actor.name || 'Someone', e.viaAi);
	const generic = { title: `${who} made a change`, changes: [] };
	const before = isRec(e.before) ? e.before : null;
	const after = isRec(e.after) ? e.after : null;
	const balance = (v: unknown) =>
		isInt(v) ? balanceText({ kind, balanceCents: v, currency }) : null;
	const desc = (r: Rec | null) => quoted(r?.description);

	switch (e.action) {
		case 'account.created': {
			const name = typeof after?.name === 'string' && after.name ? after.name : 'the account';
			const changes: string[] = [];
			if (typeof after?.bankName === 'string' && after.bankName)
				changes.push(`Bank ${after.bankName}`);
			const k = kindText(after?.kind);
			if (k) changes.push(`Kind ${k}`);
			const start = balance(after?.startingBalanceCents);
			const on = dateText(after?.startingOn);
			if (start) changes.push(`Starting balance ${start}${on ? ` at the end of ${on}` : ''}`);
			return { title: `${who} added ${name}`, changes };
		}
		case 'account.renamed':
			return {
				title: `${who} renamed the account`,
				changes:
					before || after
						? [line('Name', quoted(before?.displayName), quoted(after?.displayName))]
						: []
			};
		case 'account.kind': {
			const from = kindText(before?.kind);
			const to = kindText(after?.kind);
			if (from && to && from === to) return { title: `${who} confirmed the kind`, changes: [] };
			const changes = [line('Kind', from, to)];
			if (
				before?.details ||
				before?.promotions ||
				before?.plannedPayments ||
				before?.savingsRates ||
				before?.interestPick
			) {
				changes.push('Details that no longer apply removed');
			}
			return { title: `${who} changed the kind`, changes };
		}
		case 'account.loginlink':
			if (!before && !after) return generic;
			return {
				title: `${who} changed the login page`,
				changes: [line('Login page', nonEmpty(before?.loginLink), nonEmpty(after?.loginLink))]
			};
		case 'account.hidden':
			if (typeof after?.hidden !== 'boolean') return generic;
			return { title: `${who} ${after.hidden ? 'hid' : 'showed'} the account`, changes: [] };
		case 'share.set': {
			if (!after) return generic;
			const from = rightsText(before?.rights);
			const to = rightsText(after.rights);
			return {
				title: `${who} shared the account with ${nameOf(names, after.personId)}`,
				changes: [from ? line('Rights', from, to) : `Rights ${to ?? 'changed'}`]
			};
		}
		case 'share.removed':
			if (!before) return generic;
			return {
				title: `${who} stopped sharing the account with ${nameOf(names, before.personId)}`,
				changes: []
			};
		case 'details.set':
			return {
				title: `${who} changed the details`,
				changes: detailChanges(before ?? {}, after ?? {})
			};
		case 'promotion.added': {
			if (!after) return generic;
			const changes: string[] = [];
			const owed = isInt(after.balanceCents)
				? balanceText({ kind: 'promotion', balanceCents: after.balanceCents, currency })
				: null;
			if (owed) changes.push(owed);
			const end = dateText(after.endOn);
			if (end) changes.push(`Ends ${end}`);
			const pay = money(after.paymentCents);
			if (pay) changes.push(`Payment ${pay}`);
			const name = typeof after.name === 'string' && after.name ? ` ${after.name}` : '';
			return { title: `${who} added the promotion${name}`, changes };
		}
		case 'planned.set': {
			const due = dateText(after?.dueOn);
			if (!due) return generic;
			return {
				title: `${who} planned a payment due ${due}`,
				changes: [line('Amount', money(before?.amountCents), money(after?.amountCents))]
			};
		}
		case 'planned.removed': {
			const due = dateText(before?.dueOn);
			if (!due) return generic;
			return { title: `${who} removed the planned payment due ${due}`, changes: [] };
		}
		case 'due.handled': {
			const due = dateText(after?.dueOn);
			if (!due) return generic;
			return {
				title: `${who} marked the ${after?.payoff ? 'payoff' : 'payment'} due ${due} paid another way`,
				changes: []
			};
		}
		case 'balance.confirmed': {
			const b = balance(after?.balanceCents);
			const on = dateText(after?.onDay);
			if (!b || !on) return generic;
			const promo = after?.promotionId != null ? 'a promotion balance' : 'the balance';
			return { title: `${who} confirmed ${promo}`, changes: [`${b} on ${on}`] };
		}
		case 'transaction.added': {
			const d = desc(after);
			if (!after || !d) return generic;
			const expected = after.source === 'expected' ? 'the expected ' : '';
			const changes: string[] = [];
			const amount = money(after.amountCents);
			if (amount) changes.push(`Amount ${amount}`);
			const on = dateText(after.postedOn);
			if (on) changes.push(`Date ${on}`);
			const every = repeatText(after.repeat);
			if (every) changes.push(`Repeats ${every}`);
			return { title: `${who} added ${expected}${d}`, changes };
		}
		case 'transaction.changed': {
			const d = desc(after);
			if (!before || !after || !d) return generic;
			const changes: string[] = [];
			if (!same('amountCents', before.amountCents, after.amountCents)) {
				changes.push(line('Amount', money(before.amountCents), money(after.amountCents)));
			}
			if (!same('postedOn', before.postedOn, after.postedOn)) {
				changes.push(line('Date', dateText(before.postedOn), dateText(after.postedOn)));
			}
			if (!same('description', before.description, after.description)) {
				changes.push(line('Description', desc(before), d));
			}
			if (!same('repeat', before.repeat, after.repeat)) {
				changes.push(line('Repeat', repeatText(before.repeat), repeatText(after.repeat)));
			}
			return { title: `${who} changed ${d}`, changes };
		}
		case 'transaction.removed': {
			const d = desc(before);
			if (!d) return generic;
			return { title: `${who} removed ${d}`, changes: [] };
		}
		case 'expected.matched': {
			const d = desc(before);
			if (!d) return generic;
			// A match no person made is one myFi made by itself.
			const by = e.actor == null ? 'myFi' : who;
			return { title: `${by} linked the expected ${d} to a transaction`, changes: [] };
		}
		case 'pay.matched': {
			const on = dateText(before?.payOn);
			if (typeof before?.name !== 'string' || !on) return generic;
			const by = e.actor == null ? 'myFi' : who;
			return { title: `${by} linked a deposit to pay "${before.name}" of ${on}`, changes: [] };
		}
		case 'match.acknowledged':
			return { title: `${who} acknowledged a different amount`, changes: [] };
		case 'match.amount': {
			const to = money(after?.amountCents);
			if (!to) return generic;
			if (after?.answer === 'changed') {
				return {
					title: `${who} changed the expected amount`,
					changes: [line('Expected amount', money(before?.amountCents), to)]
				};
			}
			if (after?.answer === 'kept') {
				return { title: `${who} kept the expected amount`, changes: [`Expected amount ${to}`] };
			}
			return generic;
		}
		case 'match.note': {
			if (!before || !after) return generic;
			const from = quoted(before.note);
			const to = quoted(after.note);
			if (from === null && to !== null) {
				return { title: `${who} added a note to a link`, changes: [`Note ${to}`] };
			}
			if (from !== null && to === null) {
				return { title: `${who} removed the note on a link`, changes: [] };
			}
			if (from !== null && to !== null) {
				return { title: `${who} changed the note on a link`, changes: [line('Note', from, to)] };
			}
			return generic;
		}
		case 'expected.handled': {
			const d = desc(before);
			if (!d) return generic;
			const next = dateText(after?.nextOn);
			return {
				title: `${who} marked the expected ${d} paid another way`,
				changes: next ? [`Next date ${next}`] : []
			};
		}
		case 'autoconfirm.set': {
			if (typeof after?.on !== 'boolean') return generic;
			return { title: `${who} turned auto-confirm ${after.on ? 'on' : 'off'}`, changes: [] };
		}
		case 'comment.added': {
			const d = desc(after);
			if (!d) return generic;
			return { title: `${who} commented on ${d}`, changes: [] };
		}
		case 'suggestion.rejected': {
			const d = desc(after);
			if (!d) return generic;
			return { title: `${who} rejected the suggested link for ${d}`, changes: [] };
		}
		case 'financedays.set': {
			const days = Array.isArray(after?.days) && after.days.every(isInt) ? after.days : null;
			if (!days) return generic;
			return {
				title:
					days.length === 0
						? `${who} cleared the finance days`
						: `${who} set the finance days to ${listText(days.map(String))}`,
				changes: []
			};
		}
		case 'aiaccess.set': {
			if (typeof after?.access !== 'boolean' || typeof after.changes !== 'boolean') return generic;
			const was = before ?? {};
			const out: string[] = [];
			if (was.access !== after.access) out.push(`turned AI access ${after.access ? 'on' : 'off'}`);
			if (was.changes !== after.changes) {
				out.push(after.changes ? 'allowed changes by the AI' : 'stopped changes by the AI');
			}
			if (out.length === 0) return generic;
			return {
				title: `${who} ${out[0]}`,
				changes: out.slice(1).map((c) => c.charAt(0).toUpperCase() + c.slice(1))
			};
		}
		case 'link':
		case 'unlink': {
			const r = e.action === 'link' ? after : before;
			const titles =
				typeof r?.kind === 'string' && Object.hasOwn(linkTitles, r.kind)
					? linkTitles[r.kind]
					: undefined;
			if (!r || !titles) return generic;
			return {
				title: `${who} ${e.action === 'link' ? titles[0] : titles[1]}`,
				changes: r.automatic === true ? ['Automatic'] : []
			};
		}
		case 'rate.set': {
			const to = apy(after?.rateBp);
			const from = dateText(after?.fromOn);
			if (!to || !from) return generic;
			const was = apy(before?.rateBp);
			return {
				title: `${who} set the rate to ${to} from ${from}`,
				changes: was && was !== to ? [line('Rate', was, to)] : []
			};
		}
		case 'rate.removed': {
			const was = apy(before?.rateBp);
			const from = dateText(before?.fromOn);
			if (!was || !from) return generic;
			return { title: `${who} removed the rate of ${was} from ${from}`, changes: [] };
		}
		case 'interest.picked': {
			const d = desc(after);
			if (!d) return generic;
			const was = desc(before);
			return {
				title: `${who} picked the interest payment ${d}`,
				changes: was ? [line('Interest payment', was, d)] : []
			};
		}
		case 'interest.cleared': {
			const d = desc(before);
			if (!d) return generic;
			return { title: `${who} cleared the interest payment ${d}`, changes: [] };
		}
		case 'interest.marked': {
			const row = markedRow(after);
			if (!row || typeof after?.interest !== 'boolean') return generic;
			const d = desc(after);
			const on = dateText(after.postedOn);
			return {
				title: `${who} marked ${row} as ${after.interest ? 'interest' : 'not interest'}`,
				changes: d && on ? [`${d} on ${on}`] : []
			};
		}
		case 'interest.unmarked': {
			const row = markedRow(before);
			if (!row) return generic;
			return { title: `${who} cleared the interest mark on ${row}`, changes: [] };
		}
		default:
			return budgetText(e.action, who, before, after, accounts) ?? generic;
	}
}

/**
 * Names for an account's history: each person by ID, and each actor the
 * entries name that the list of people lacks.
 */
export function historyNames(
	people: { id: number; name: string }[],
	entries: { actor?: { id: number; name: string } }[]
): ReadonlyMap<number, string> {
	const out = new Map(people.map((p) => [p.id, p.name]));
	for (const e of entries) if (e.actor && !out.has(e.actor.id)) out.set(e.actor.id, e.actor.name);
	return out;
}
