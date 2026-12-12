// Plain words for the change history. A history entry holds the record before
// and after a change, as the server stored it. Amounts are integer cents and
// go through formatCents only. Anything unexpected in a record reads as a
// generic change and never throws.
import type { components } from './api/schema';
import { formatBp, formatCents } from './money.ts';
import { isMonth, monthLabel } from './months.ts';

export type HistoryEntry = components['schemas']['HistoryEntry'];

type Rec = Record<string, unknown>;
type Portion = { personId: number; bp: number };

function isRec(v: unknown): v is Rec {
	return typeof v === 'object' && v !== null && !Array.isArray(v);
}

function isInt(v: unknown): v is number {
	return Number.isSafeInteger(v);
}

function nameOf(names: Map<number, string>, id: unknown): string {
	return (isInt(id) && names.get(id)) || 'Someone';
}

function actorName(e: HistoryEntry, names: Map<number, string>): string {
	if (e.actor == null) return 'Recurring bill';
	return names.get(e.actor.id) || e.actor.name || 'Someone';
}

const dayPattern = /^(\d{4})-(\d{2})-(\d{2})$/;

/** "2026-11-05" becomes "5 November 2026". */
function longDate(d: unknown): string | null {
	if (typeof d !== 'string') return null;
	const m = dayPattern.exec(d);
	if (!m || !isMonth(`${m[1]}-${m[2]}`)) return null;
	return `${parseInt(m[3]!, 10)} ${monthLabel(`${m[1]}-${m[2]}`)}`;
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
	['date', (a, b) => line('Date', longDate(a), longDate(b))],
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

function formatter(timeZone: string, opts: Intl.DateTimeFormatOptions, locale: string) {
	try {
		return new Intl.DateTimeFormat(locale, { ...opts, timeZone });
	} catch {
		return new Intl.DateTimeFormat(locale, { ...opts, timeZone: 'UTC' });
	}
}

/** A time as "12 December 2026" in the install time zone. */
export function formatDay(iso: string, timeZone: string): string {
	const t = new Date(iso);
	if (Number.isNaN(t.getTime())) return iso;
	return formatter(timeZone, { day: 'numeric', month: 'long', year: 'numeric' }, 'en-GB').format(t);
}

/** A time as "12 December 2026, 8:05 AM" in the install time zone. */
export function formatDayTime(iso: string, timeZone: string): string {
	const t = new Date(iso);
	if (Number.isNaN(t.getTime())) return iso;
	const time = formatter(timeZone, { hour: 'numeric', minute: '2-digit' }, 'en-US').format(t);
	return `${formatDay(iso, timeZone)}, ${time}`;
}
