// The change history in plain words. A history entry holds the record before
// and after a change, as the server stored it. historyRow turns one into what
// the list shows: what was done (the tag), to what, and each field's old and
// new value. Amounts are integer cents and go through the money helpers only.
// Anything unexpected in a record reads as a generic change and never throws.
import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';
import { panelTitle } from './financeDayScreen.ts';
import { closedDayLabels, scheduleText } from './income.ts';
import { exactMoney, formatBp, formatMoney } from './money.ts';
import { isMonth, monthLabel } from './months.ts';
import { kindLabel } from './overview.ts';
import { formatApy } from './savings.ts';

type Schemas = components['schemas'];
export type HistoryEntry = Schemas['AllHistoryEntry'];
type AccountHistoryEntry = Schemas['AccountHistoryEntry'];
type Kind = Schemas['AccountKind'];
type PaySchedule = Schemas['PaySchedule'];
type ClosedDay = components['schemas']['ClosedDay'];

/** What a change did: the coloured tag at the start of its line. */
export type HistoryAction =
	| 'Added'
	| 'Changed'
	| 'Removed'
	| 'Linked'
	| 'Unlinked'
	| 'Settled'
	| 'Reopened'
	| 'Shared'
	| 'Confirmed'
	| 'Rejected'
	| 'Commented'
	| 'Paid';

/**
 * One field of a change. No from means it had no value, no to means it has
 * none now, and neither means its values cannot be shown.
 */
export type FieldChange = { field: string; from: string | null; to: string | null };

type Told = {
	action: HistoryAction;
	/** What changed: a bill, a transaction, a setting. */
	what: string;
	/** What sort of thing it is, in small text after the name. */
	kind?: string;
	changes: FieldChange[];
	/**
	 * True when the changes are the values of something added, removed or
	 * settled: one value each, not a before and an after.
	 */
	values?: boolean;
};

export type HistoryRow = Told & {
	key: string;
	at: string;
	who: string;
	/** An AI client made the change for who. */
	ai: boolean;
	/** The group, account or panel changed, or Profile. */
	place: string;
};

/** The names a history needs. Any it lacks read "Someone" or "another account". */
export type HistoryNames = {
	people: ReadonlyMap<number, string>;
	/** Bill types, of every group. */
	types?: ReadonlyMap<number, string>;
	/** The accounts the reader can see. */
	accounts?: ReadonlyMap<number, string>;
	selfId?: number;
};

type Rec = Record<string, unknown>;
/** Reads a value of a record, which also says what its amounts are in. */
type Read = (v: unknown, r: Rec) => string | null;

function isRec(v: unknown): v is Rec {
	return typeof v === 'object' && v !== null && !Array.isArray(v);
}

function isInt(v: unknown): v is number {
	return Number.isSafeInteger(v);
}

function text(v: unknown): string | null {
	return typeof v === 'string' && v !== '' ? v : null;
}

function count(v: unknown): string | null {
	return isInt(v) ? String(v) : null;
}

/**
 * An amount in the currency its record names. An older record can be without one: the
 * account or bill may have had another then, so the text says that it is not known.
 */
function money(v: unknown, r: Rec): string | null {
	return isInt(v) ? inCurrency(v, r, formatMoney) : null;
}

function inCurrency(c: number, r: Rec, format: (c: number, currency: string) => string): string {
	const currency = text(r.currency);
	return currency
		? format(c, currency)
		: `${format(c, 'USD').replace('$', '')} (currency not known)`;
}

function rate(v: unknown): string | null {
	return isInt(v) ? formatBp(v) : null;
}

/** A savings rate in basis points: 410 becomes "4.10%". */
function apy(v: unknown): string | null {
	return isInt(v) && v >= 0 && v <= 10000 ? formatApy(v) : null;
}

function monthText(v: unknown): string | null {
	return typeof v === 'string' && isMonth(v) ? monthLabel(v) : null;
}

/** A date in the person's format, or null when d is not a date. */
function dateText(d: unknown): string | null {
	if (typeof d !== 'string') return null;
	const m = /^(\d{4}-\d{2})-\d{2}$/.exec(d);
	return m && isMonth(m[1]) ? formatDate(d) : null;
}

function onOff(v: unknown): string | null {
	return typeof v === 'boolean' ? (v ? 'On' : 'Off') : null;
}

const kinds = new Set<string>(['checking', 'savings', 'card', 'loan', 'promotion']);

function kindText(v: unknown): string | null {
	return typeof v === 'string' && kinds.has(v) ? kindLabel(v as Kind) : null;
}

function rightsText(v: unknown): string | null {
	if (v === 'view') return 'View';
	if (v === 'edit') return 'Edit';
	return null;
}

/** How an expected transaction repeats, or null for never. */
function repeatText(v: unknown): string | null {
	if (v === 'monthly') return 'Every month';
	if (v === 'yearly') return 'Every year';
	return null;
}

const payField = 'How you pay it';

// How a card is paid, as the record names it. The default is left out.
function cardPayment(v: unknown): string | null {
	if (v === 'finance_day') return 'In full every finance day';
	if (v === 'amount') return 'A set amount each month';
	return null;
}

function loanType(v: unknown): string | null {
	const t = text(v);
	return t && t.charAt(0).toUpperCase() + t.slice(1).replaceAll('_', ' ');
}

type Portion = { personId: number; bp: number };

function portionsOf(v: unknown): Portion[] | null {
	if (!Array.isArray(v)) return null;
	const out: Portion[] = [];
	for (const p of v) {
		if (!isRec(p) || !isInt(p.personId) || !isInt(p.bp)) return null;
		if (p.bp > 0) out.push({ personId: p.personId, bp: p.bp });
	}
	return out;
}

function same(key: string, a: unknown, b: unknown): boolean {
	if (key === 'portions') {
		const id = (v: unknown) =>
			(portionsOf(v) ?? [])
				.map((p) => `${p.personId}:${p.bp}`)
				.sort()
				.join(',');
		return id(a) === id(b);
	}
	return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}

// A record's fields that history shows, in the order shown: the record's key,
// the words for it, and how its value reads.
type Fields = [key: string, field: string, read: Read][];

/**
 * Each field that differs between two records. The same number in another currency does,
 * when both records name theirs.
 */
function diff(fields: Fields, before: Rec, after: Rec): FieldChange[] {
	const [was, is] = [before.currency, after.currency];
	const moved = !!was && !!is && was !== is;
	const changed = (key: string) =>
		!same(key, before[key], after[key]) || (moved && key.endsWith('Cents') && isInt(after[key]));
	return fields
		.filter(([key]) => changed(key))
		.map(([key, field, read]) => ({
			field,
			from: read(before[key], before),
			to: read(after[key], after)
		}));
}

/** Each field a record has a value for. */
function values(fields: Fields, r: Rec): FieldChange[] {
	return fields.flatMap(([key, field, read]) => {
		const to = read(r[key], r);
		return to === null ? [] : [{ field, from: null, to }];
	});
}

/** Whether a record differs in a key that fields leaves out. */
function differsElsewhere(fields: Fields, quiet: string[], before: Rec, after: Rec): boolean {
	const known = new Set([...fields.map(([k]) => k), ...quiet]);
	const keys = new Set([...Object.keys(before), ...Object.keys(after)]);
	return [...keys].some((k) => !known.has(k) && !same(k, before[k], after[k]));
}

function person(names: HistoryNames): Read {
	return (v) => (isInt(v) ? names.people.get(v) || 'Someone' : null);
}

function account(names: HistoryNames): Read {
	return (v) => (isInt(v) ? (names.accounts?.get(v) ?? 'another account') : null);
}

function split(names: HistoryNames): Read {
	return (v) => {
		const list = portionsOf(v);
		if (!list) return null;
		if (list.length === 0) return 'nobody';
		return list
			.map((p) => `${names.people.get(p.personId) || 'Someone'} ${formatBp(p.bp)}`)
			.join(', ');
	};
}

function billFields(names: HistoryNames): Fields {
	return [
		['actualCents', 'Amount', money],
		['expectedCents', 'Expected amount', money],
		['payee', 'Payee', text],
		['billTypeId', 'Type', (v) => (isInt(v) ? (names.types?.get(v) ?? null) : null)],
		['payerId', 'Paid by', person(names)],
		['date', 'Date', dateText],
		['month', 'Month', monthText],
		['comment', 'Comment', text],
		['portions', 'Split', split(names)]
	];
}

/** The fields of the recurring.* rows, which are from before a bill could be private. */
function recurringFields(names: HistoryNames): Fields {
	return [
		['payee', 'Payee', text],
		['expectedCents', 'Expected amount', money],
		['payerId', 'Paid by', person(names)],
		['dayOfMonth', 'Day of the month', count],
		['startMonth', 'Starts', monthText]
	];
}

function yesNo(v: unknown): string | null {
	return typeof v === 'boolean' ? (v ? 'Yes' : 'No') : null;
}

const repeats: Record<string, string> = { never: 'Never', monthly: 'Monthly', yearly: 'Yearly' };

/** A bill's record with the fields of its split beside its own. */
function withSplit(r: Rec, names: HistoryNames): Rec {
	const { split: s, ...rest } = r;
	if (!isRec(s))
		return { ...rest, billType: isInt(r.billTypeId) ? names.types?.get(r.billTypeId) : null };
	return {
		...rest,
		// The server leaves out the name of a group that the reader has left.
		group: text(s.groupName) ?? 'a group',
		billType: text(s.billTypeName),
		payerId: s.payerId,
		portions: s.portions,
		splitFrom: s.firstOn
	};
}

/** The change of a bill or of one of its due dates, or null when the record is malformed. */
function billTold(
	action: string,
	before: Rec | null,
	after: Rec | null,
	names: HistoryNames
): Told | null {
	const what = text(after?.name) ?? text(before?.name);
	if (!what) return null;
	const from = before && withSplit(before, names);
	const to = after && withSplit(after, names);
	if (action === 'bill.due' || action === 'bill.dueremoved') {
		const on = dateText(before?.dueOn ?? after?.dueOn);
		if (!from || !on) return null;
		const due: Fields = [
			['dueOn', 'Due date', dateText],
			['expectedCents', 'Expected amount', money],
			['actualCents', 'Actual amount', money],
			['closed', 'Paid another way', yesNo],
			['comment', 'Comment', text],
			['billType', 'Bill type', text],
			['payerId', 'Paid by', person(names)],
			['portions', 'Percentages', split(names)]
		];
		if (action === 'bill.dueremoved') {
			const kept = due.filter(([key]) => key !== 'dueOn' && key !== 'closed');
			const changes = values(kept, from);
			return { action: 'Removed', what, kind: `Due ${on}`, changes, values: true };
		}
		return to && { action: 'Changed', what, kind: `Due ${on}`, changes: diff(due, from, to) };
	}
	const fields: Fields = [
		['name', 'Name', text],
		['expectedCents', 'Expected amount', money],
		['firstOn', 'First due date', dateText],
		['repeat', 'Repeat', (v) => repeats[String(v)] ?? null],
		['paidFromAccountId', 'Paid from', account(names)],
		['group', 'Split with', text],
		['billType', 'Bill type', text],
		['payerId', 'Paid by', person(names)],
		['portions', 'Percentages', split(names)],
		['splitFrom', 'Split from', dateText]
	];
	if (action === 'bill.changed') {
		if (!from || !to) return null;
		return { action: 'Changed', what, kind: 'Bill', changes: diff(fields, from, to) };
	}
	if (action === 'bill.stopped') {
		const repeat = repeats[String(before?.repeat)] ?? null;
		return {
			action: 'Changed',
			what,
			kind: 'Bill',
			changes: [{ field: 'Repeat', from: repeat, to: 'Stopped' }]
		};
	}
	const r = action === 'bill.added' ? to : action === 'bill.removed' ? (from ?? to) : null;
	if (!r) return null;
	return {
		action: action === 'bill.added' ? 'Added' : 'Removed',
		what,
		kind: 'Bill',
		changes: values(fields.slice(1), r),
		values: true
	};
}

const billActions = new Set([
	'bill.added',
	'bill.changed',
	'bill.stopped',
	'bill.removed',
	'bill.due',
	'bill.dueremoved'
]);

/** The change of a group's record, or null when the record is malformed. */
function groupTold(e: HistoryEntry, before: Rec | null, after: Rec | null, names: HistoryNames) {
	const told = (t: Told): Told => t;
	const payee = text(after?.payee) ?? text(before?.payee);
	const name = text(after?.name) ?? text(before?.name);
	const month = isMonth(e.month) ? monthLabel(e.month) : 'A month';

	switch (e.action) {
		case 'bill.created':
		case 'bill.paid':
		case 'bill.deleted': {
			const r = e.action === 'bill.deleted' ? before : after;
			if (!r || !text(r.payee)) return null;
			// An expected amount says nothing more once the actual one is known.
			const fields = billFields(names).filter(
				([key]) => key !== 'payee' && !(key === 'expectedCents' && isInt(r.actualCents))
			);
			return told({
				action:
					e.action === 'bill.deleted' ? 'Removed' : e.action === 'bill.paid' ? 'Paid' : 'Added',
				what: r.payee as string,
				kind: 'Bill',
				changes: values(fields, r),
				values: true
			});
		}
		case 'bill.updated': {
			if (!before || !after || !text(after.payee)) return null;
			const fields = billFields(names);
			const changes = diff(fields, before, after);
			// Older rows have recurringBillId, the bill that made the payment.
			if (differsElsewhere(fields, ['id', 'recurringBillId', 'currency'], before, after)) {
				changes.push({ field: 'Other details', from: null, to: null });
			}
			return told({ action: 'Changed', what: after.payee as string, kind: 'Bill', changes });
		}
		case 'month.settled': {
			const list = Array.isArray(after?.transfers) ? after.transfers.filter(isRec) : [];
			const who = person(names);
			const changes = list.flatMap((t) => {
				const [from, to, amount] = [
					who(t.fromPersonId, t),
					who(t.toPersonId, t),
					money(t.cents, after!)
				];
				return from && to && amount
					? [{ field: `${from} paid ${to}`, from: null, to: amount }]
					: [];
			});
			if (after && changes.length === 0) {
				changes.push({ field: 'Transfers', from: null, to: 'None' });
			}
			return told({ action: 'Settled', what: month, changes, values: true });
		}
		case 'month.reopened':
			return told({ action: 'Reopened', what: month, changes: [] });
		case 'group.created':
			return name && told({ action: 'Added', what: name, kind: 'Group', changes: [] });
		case 'group.renamed': {
			const from = text(before?.name);
			const to = text(after?.name);
			if (!from || !to) return null;
			return told({
				action: 'Changed',
				what: to,
				kind: 'Group',
				changes: [{ field: 'Name', from, to }]
			});
		}
		case 'member.added':
		case 'member.removed':
			return (
				name &&
				told({
					action: e.action === 'member.added' ? 'Added' : 'Removed',
					what: name,
					kind: 'Group member',
					changes: []
				})
			);
		case 'billtype.created':
			return (
				name &&
				told({
					action: 'Added',
					what: name,
					kind: 'Bill type',
					changes: values([['portions', 'Default split', split(names)]], after ?? {}),
					values: true
				})
			);
		case 'billtype.updated':
			if (!before || !after || !name) return null;
			return told({
				action: 'Changed',
				what: name,
				kind: 'Bill type',
				changes: diff(
					[
						['name', 'Name', text],
						['portions', 'Default split', split(names)]
					],
					before,
					after
				)
			});
		case 'billtype.archived':
			return name && told({ action: 'Removed', what: name, kind: 'Bill type', changes: [] });
		// The recurring.* kinds are in older rows only.
		case 'recurring.created':
			if (!after || !text(after.payee)) return null;
			return told({
				action: 'Added',
				what: after.payee as string,
				kind: 'Bill',
				changes: values(recurringFields(names).slice(1), after),
				values: true
			});
		case 'recurring.updated':
			if (!before || !after || !text(after.payee)) return null;
			return told({
				action: 'Changed',
				what: after.payee as string,
				kind: 'Bill',
				changes: diff(recurringFields(names), before, after)
			});
		case 'recurring.stopped':
			return (
				payee &&
				told({
					action: 'Changed',
					what: payee,
					kind: 'Bill',
					changes: [{ field: 'Repeats', from: 'Every month', to: 'Stopped' }]
				})
			);
		case 'autoconfirm.set':
			return payee && autoConfirm(after, payee, 'Bill');
		default:
			return null;
	}
}

function autoConfirm(after: Rec | null, what: string, kind?: string): Told | null {
	if (typeof after?.on !== 'boolean') return null;
	const change = { field: 'Auto-confirm', from: onOff(!after.on), to: onOff(after.on) };
	return { action: 'Changed', what, ...(kind ? { kind } : {}), changes: [change] };
}

/** A setting whose name says it all: "Kind", with its old and new value. */
function setting(what: string, from: string | null, to: string | null): Told {
	return { action: 'Changed', what, changes: [{ field: what, from, to }] };
}

// The fields of an account's details record, in the order the form asks for
// them.
function detailFields(names: HistoryNames): Fields {
	return [
		['dueDay', 'Due day', count],
		['rateBp', 'Interest rate', rate],
		['loanType', 'Loan type', loanType],
		['originalCents', 'Original amount', money],
		['firstPaymentOn', 'First payment', dateText],
		['cardPayment', payField, cardPayment],
		['minPaymentCents', 'Minimum payment', money],
		['minPaymentBp', 'Minimum payment', rate],
		['minPaymentFloorCents', 'Minimum payment at least', money],
		['paymentCents', 'Payment', money],
		['termMonths', 'Term in months', count],
		['payoffOn', 'Paid off by', dateText],
		['purchaseOn', 'Purchased', dateText],
		['purchaseCents', 'Purchase amount', money],
		['promoEndOn', 'Promotion ends', dateText],
		['postPromoRateBp', 'Rate after the promotion', rate],
		['payoffDays', 'Days to pay off before the end', count],
		['paidFrom', 'Paid from', accountOrHidden(names)]
	];
}

/** Reads an account that onOneKey put under one key. */
function accountOrHidden(names: HistoryNames): Read {
	return (v, r) => (v === 'hidden' ? 'another account' : account(names)(v, r));
}

/**
 * A record with one of its accounts under key. The server names an account that the reader
 * cannot see only as hidden: paidFromHidden in place of paidFromAccountId.
 */
function onOneKey(r: Rec, key: string, id: string, hidden: string): Rec {
	const { [id]: seen, [hidden]: unseen, ...rest } = r;
	return { ...rest, [key]: unseen === true ? 'hidden' : seen };
}

const withPaidFrom = (r: Rec) => onOneKey(r, 'paidFrom', 'paidFromAccountId', 'paidFromHidden');

/** The change of a promotion's payoff account; name is that of one inside a card. */
function payoffAccountTold(
	before: Rec | null,
	after: Rec | null,
	name: string | null,
	names: HistoryNames
): Told | null {
	if (!before || !after) return null;
	const field = 'Payoff account';
	const [from, to] = [before, after].map((r) =>
		onOneKey(r, 'payoffAccount', 'payoffAccountId', 'payoffAccountHidden')
	) as [Rec, Rec];
	const changes = diff([['payoffAccount', field, accountOrHidden(names)]], from, to);
	// Only a change between two hidden accounts leaves nothing to see.
	if (changes.length === 0) changes.push({ field, from: null, to: null });
	return {
		action: 'Changed',
		what: name ?? field,
		...(name ? { kind: '0% promotion' } : {}),
		changes
	};
}

/** A Savings deposit that was set, changed or removed. */
function depositTold(before: Rec | null, after: Rec | null, names: HistoryNames): Told | null {
	const fields: Fields = [
		['amountCents', 'Amount', money],
		['from', 'From account', accountOrHidden(names)],
		['personId', 'On the finance days of', person(names)]
	];
	const [was, is] = [before, after].map(
		(r) => r && onOneKey(r, 'from', 'fromAccountId', 'fromAccountHidden')
	);
	const what = 'Savings deposit';
	if (was && is) {
		const changes = diff(fields, was, is);
		// Only a change between two hidden accounts leaves nothing to see.
		if (changes.length === 0) changes.push({ field: 'From account', from: null, to: null });
		return { action: 'Changed', what, changes };
	}
	const r = is ?? was;
	if (!r) return null;
	return { action: is ? 'Added' : 'Removed', what, changes: values(fields, r), values: true };
}

function detailsTold(before: Rec | null, after: Rec | null, names: HistoryNames): Told | null {
	if (!after) return null;
	const fields = detailFields(names);
	const to = withPaidFrom(after);
	if (!before) {
		return { action: 'Added', what: 'Details', changes: values(fields, to), values: true };
	}
	const changes = diff(fields, withPaidFrom(before), to);
	// A card with no choice recorded is paid in full by its due date.
	for (const c of changes) {
		if (c.field !== payField) continue;
		c.from ??= 'In full by the due date';
		c.to ??= 'In full by the due date';
	}
	// Only a change between two hidden accounts leaves nothing to see.
	if (changes.length === 0) changes.push({ field: 'Paid from', from: null, to: null });
	return { action: 'Changed', what: 'Details', changes };
}

const transactionFields: Fields = [
	['amountCents', 'Amount', money],
	['postedOn', 'Date', dateText],
	['description', 'Description', text],
	['repeat', 'Repeat', repeatText]
];

function transactionTold(action: HistoryAction, before: Rec | null, after: Rec | null) {
	const r = after ?? before;
	const what = text(r?.description);
	if (!r || !what) return null;
	const kind = r.source === 'expected' ? 'Expected transaction' : 'Transaction';
	if (before && after) {
		return { action, what, kind, changes: diff(transactionFields, before, after) };
	}
	const fields = transactionFields.filter(([key]) => key !== 'description');
	return { action, what, kind, changes: values(fields, r), values: true };
}

const linkNames: Record<string, string> = {
	bill: 'Bill payment',
	payment: 'Payment',
	transfer: 'Transfer',
	expected: 'Expected transaction',
	pay: 'Pay'
};

/**
 * What arrived of a payment, when that is in another currency than the payment or the
 * payment is hidden.
 */
function arrived(v: unknown, r: Rec): string | null {
	const currency = text(r.arrivedCurrency);
	const own = isInt(r.amountCents) && currency === r.currency;
	return isInt(v) && currency && !own ? formatMoney(v, currency) : null;
}

/**
 * A linked payment or transfer whose bank changed its amount, or whose account changed its
 * currency.
 */
function paymentTold(before: Rec, after: Rec, names: HistoryNames): Told {
	const paid: Read = (v, r) => {
		const amount = isInt(v) ? money(Math.abs(v), r) : null;
		return amount && (v as number) > 0 ? `${amount} came back` : amount;
	};
	const what = text(after.description);
	const link = after.kind === 'transfer' ? linkNames.transfer! : linkNames.payment!;
	// In one currency what arrived is the amount, unless one of the two banks says otherwise.
	const onlyArrived =
		before.amountCents === after.amountCents && before.currency === after.currency;
	const differs = [before, after].some(
		(r) => isInt(r.amountCents) && isInt(r.arrivedCents) && r.arrivedCents !== -r.amountCents
	);
	const arrivedIn = text(before.arrivedCurrency) ?? text(after.arrivedCurrency);
	const twoCurrencies = [before, after].some(
		(r) => (text(r.arrivedCurrency) ?? arrivedIn) !== text(r.currency)
	);
	const [was, is] = [before, after].map((r) =>
		(onlyArrived || twoCurrencies || differs) && isInt(r.arrivedCents) && text(r.arrivedCurrency)
			? formatMoney(r.arrivedCents, r.arrivedCurrency as string)
			: null
	);
	const pays = isInt(after.targetAccountId) ? names.accounts?.get(after.targetAccountId) : null;
	return {
		action: 'Changed',
		what: what ?? link,
		...(what || pays
			? { kind: `${what ? link : ''}${what && pays ? ' to ' : ''}${pays ?? ''}` }
			: {}),
		changes: [
			...diff([['amountCents', 'Amount', paid]], before, after),
			...(was !== is ? [{ field: 'Amount that arrived', from: was ?? null, to: is ?? null }] : [])
		]
	};
}

/** A link made or undone. The server names the transaction and the bill the reader can see. */
function linkTold(action: 'Linked' | 'Unlinked', r: Rec | null, names: HistoryNames): Told | null {
	if (typeof r?.kind !== 'string' || !Object.hasOwn(linkNames, r.kind)) return null;
	const link = linkNames[r.kind]!;
	const what = text(r.description);
	// How much moved: the name already says which way.
	const amount = isInt(r.amountCents) ? money(Math.abs(r.amountCents), r) : null;
	const small = [
		what && (amount ? `${link} of ${amount}` : link),
		r.automatic === true && 'Automatic'
	];
	const kind = small.filter(Boolean).join(', ');
	return {
		action,
		what: what ?? link,
		...(kind ? { kind } : {}),
		changes: values(
			[
				['payee', 'Bill', text],
				['arrivedCents', 'Amount that arrived', arrived],
				['targetAccountId', 'Pays', (v) => (isInt(v) ? (names.accounts?.get(v) ?? null) : null)]
			],
			r
		),
		values: true
	};
}

const schedules = new Set(['weekly', 'biweekly', 'semimonthly', 'monthly']);

/** When pay arrives: "On the 1st and 15th from Nov 1, 2026", or null for a malformed record. */
function payDays(r: Rec): string | null {
	if (typeof r.schedule !== 'string' || !schedules.has(r.schedule) || !dateText(r.startOn)) {
		return null;
	}
	return scheduleText({
		schedule: r.schedule as PaySchedule,
		day1: isInt(r.day1) ? r.day1 : undefined,
		day2: isInt(r.day2) ? r.day2 : undefined,
		startOn: r.startOn as string,
		stoppedOn: dateText(r.stoppedOn) ? (r.stoppedOn as string) : undefined
	});
}

/** A pay record with its schedule in words, or null when it is not one. */
function payOf(r: Rec | null): Rec | null {
	if (!r || !text(r.name) || !isInt(r.amountCents) || !isInt(r.accountId)) return null;
	const days = payDays(r);
	const closed = closedDayLabels[r.closedDay as ClosedDay];
	return days ? { ...r, days, closed } : null;
}

function payTold(action: string, before: Rec | null, after: Rec | null, names: HistoryNames) {
	const from = payOf(before);
	const to = payOf(after);
	const fields: Fields = [
		['name', 'Name', text],
		['amountCents', 'Each payment', money],
		['days', 'Schedule', text],
		['closed', 'On a weekend or holiday', text],
		['accountId', 'Arrives in', account(names)]
	];
	if (action === 'pay.updated') {
		if (!from || !to) return null;
		return {
			action: 'Changed',
			what: to.name as string,
			kind: 'Pay',
			changes: diff(fields, from, to)
		} satisfies Told;
	}
	const r = action === 'pay.added' ? to : from;
	if (!r) return null;
	return {
		action: action === 'pay.added' ? 'Added' : 'Removed',
		what: r.name as string,
		kind: 'Pay',
		changes: values(fields.slice(1), r),
		values: true
	} satisfies Told;
}

/** The change of an account's, a panel's or a profile's record, or null when it is malformed. */
function accountTold(
	e: HistoryEntry,
	before: Rec | null,
	after: Rec | null,
	names: HistoryNames
): Told | null {
	const read = (f: Read, key: string, r: Rec | null) => (r ? f(r[key], r) : null);
	const description = text(after?.description) ?? text(before?.description);
	const name = text(after?.name) ?? text(before?.name);

	switch (e.action) {
		case 'account.created': {
			const start = read(money, 'startingBalanceCents', after);
			const on = dateText(after?.startingOn);
			return {
				action: 'Added',
				what: name ?? 'Account',
				kind: 'Account',
				changes: [
					...values(
						[
							['bankName', 'Bank', text],
							['kind', 'Kind', kindText]
						],
						after ?? {}
					),
					...(start
						? [{ field: on ? `Balance on ${on}` : 'Starting balance', from: null, to: start }]
						: [])
				],
				values: true
			};
		}
		case 'account.renamed':
			if (!before && !after) return null;
			return setting('Name', text(before?.displayName), text(after?.displayName));
		case 'account.kind': {
			const from = kindText(before?.kind);
			const to = kindText(after?.kind);
			if (!to) return null;
			if (from === to) {
				return {
					action: 'Confirmed',
					what: 'Kind',
					changes: [{ field: 'Kind', from: null, to }],
					values: true
				};
			}
			const told = setting('Kind', from, to);
			const dropped = ['details', 'promotions', 'plannedPayments', 'savingsRates', 'interestPick'];
			if (dropped.some((k) => before?.[k])) {
				told.changes.push({ field: 'Details of the old kind', from: null, to: 'Removed' });
			}
			return told;
		}
		case 'account.loginlink':
			if (!before && !after) return null;
			return setting('Login page', text(before?.loginLink), text(after?.loginLink));
		case 'account.hidden':
			if (typeof after?.hidden !== 'boolean') return null;
			return after.hidden
				? setting('Account', 'Shown', 'Hidden')
				: setting('Account', 'Hidden', 'Shown');
		case 'share.set':
		case 'share.removed': {
			const r = after ?? before;
			const who = read(person(names), 'personId', r);
			if (!r || !who) return null;
			const removed = e.action === 'share.removed';
			return {
				action: removed ? 'Removed' : before ? 'Changed' : 'Shared',
				what: who,
				kind: 'Sharing',
				changes: [
					{
						field: 'Rights',
						from: removed ? null : rightsText(before?.rights),
						to: rightsText(r.rights)
					}
				],
				values: removed || !before
			};
		}
		case 'details.set':
			return detailsTold(before, after, names);
		case 'promotion.added':
			if (!after) return null;
			return {
				action: 'Added',
				what: name ?? 'Promotion',
				kind: '0% promotion',
				changes: values(
					[
						['balanceCents', 'Balance', money],
						['purchaseCents', 'Purchase amount', (v, r) => (v === 0 ? null : money(v, r))],
						['purchaseOn', 'Purchased', dateText],
						['endOn', 'Ends', dateText],
						['paymentCents', 'Payment', money],
						['postPromoRateBp', 'Rate after it ends', rate],
						['payoffDays', 'Days to pay off before the end', count]
					],
					after
				),
				values: true
			};
		case 'promotion.changed':
			if (!before || !after || !name) return null;
			return {
				action: 'Changed',
				what: name,
				kind: '0% promotion',
				changes: diff(
					[
						['name', 'Name', text],
						['purchaseCents', 'Purchase amount', money],
						['payoffDays', 'Days to pay off before the end', count]
					],
					before,
					after
				)
			};
		case 'promotion.payoffaccount':
			return payoffAccountTold(before, after, name, names);
		case 'deposit.set':
		case 'deposit.removed':
			return depositTold(before, after, names);
		case 'escrow.set':
		case 'escrow.removed': {
			const r = after ?? before;
			const from = dateText(r?.fromOn);
			if (!r || !from) return null;
			return amountOf(
				e.action === 'escrow.removed',
				{ what: 'Escrow', kind: `From ${from}` },
				read(money, 'amountCents', before),
				read(money, 'amountCents', after)
			);
		}
		case 'planned.set':
		case 'planned.removed': {
			const due = dateText((after ?? before)?.dueOn);
			if (!due) return null;
			return amountOf(
				e.action === 'planned.removed',
				{ what: 'Planned payment', kind: `Due ${due}` },
				read(money, 'amountCents', before),
				read(money, 'amountCents', after)
			);
		}
		case 'due.handled': {
			const due = dateText(after?.dueOn);
			if (!due) return null;
			return {
				action: 'Paid',
				what: `${after?.payoff ? 'Payoff' : 'Payment'} due ${due}`,
				kind: 'Paid another way',
				changes: []
			};
		}
		case 'due.unhandled': {
			const due = dateText(before?.dueOn);
			if (!due) return null;
			return {
				action: 'Changed',
				what: `${before?.payoff ? 'Payoff' : 'Payment'} due ${due}`,
				changes: [{ field: 'Paid another way', from: 'Yes', to: 'No' }]
			};
		}
		case 'balance.confirmed': {
			const to = read(money, 'balanceCents', after);
			const on = dateText(after?.onDay);
			if (!to || !on) return null;
			return {
				action: 'Confirmed',
				what: after?.promotionId != null ? 'Promotion balance' : 'Balance',
				kind: `On ${on}`,
				changes: [{ field: 'Balance', from: null, to }],
				values: true
			};
		}
		case 'transaction.added':
			return after && transactionTold('Added', null, after);
		case 'transaction.changed':
			return before && after && transactionTold('Changed', before, after);
		case 'transaction.removed':
			return before && transactionTold('Removed', before, null);
		case 'expected.matched':
		case 'expected.handled': {
			if (!description) return null;
			const handled = e.action === 'expected.handled';
			return {
				action: handled ? 'Paid' : 'Linked',
				what: description,
				kind: handled ? 'Expected transaction, paid another way' : 'Expected transaction',
				changes: values([['nextOn', 'Next date', dateText]], after ?? {}),
				values: true
			};
		}
		case 'pay.matched':
		case 'pay.missed': {
			const r = e.action === 'pay.matched' ? before : after;
			const on = dateText(r?.payOn);
			if (!r || !name || !on) return null;
			return e.action === 'pay.matched'
				? { action: 'Linked', what: name, kind: `Pay of ${on}`, changes: [] }
				: {
						action: 'Changed',
						what: name,
						kind: `Pay of ${on}`,
						changes: [{ field: 'Deposit', from: 'Expected', to: 'Not coming' }]
					};
		}
		case 'match.acknowledged':
			return { action: 'Confirmed', what: 'Different amount', kind: 'Link', changes: [] };
		case 'match.amount': {
			const answer = after?.answer;
			if (answer !== 'changed' && answer !== 'kept') return null;
			const to = read(money, 'amountCents', after);
			// The server leaves out the amount of a bill that the reader does not see.
			if (!to) {
				return {
					action: answer === 'changed' ? 'Changed' : 'Confirmed',
					what: 'Expected amount',
					changes: []
				};
			}
			if (answer === 'changed') {
				return setting('Expected amount', read(money, 'amountCents', before), to);
			}
			return {
				action: 'Confirmed',
				what: 'Expected amount',
				changes: [{ field: 'Expected amount', from: null, to }],
				values: true
			};
		}
		case 'autoconfirm.set':
			return autoConfirm(after, 'Auto-confirm');
		case 'comment.added':
			if (!description) return null;
			return { action: 'Commented', what: description, kind: 'Transaction', changes: [] };
		case 'suggestion.rejected':
			if (!description) return null;
			return { action: 'Rejected', what: description, kind: 'Suggested link', changes: [] };
		case 'financedays.set': {
			const days: Read = (v) =>
				Array.isArray(v) && v.length > 0 && v.every(isInt) ? v.join(', ') : null;
			if (!Array.isArray(after?.days) || !after.days.every(isInt)) return null;
			return setting('Finance days', read(days, 'days', before), read(days, 'days', after));
		}
		case 'aiaccess.set': {
			if (typeof after?.access !== 'boolean' || typeof after.changes !== 'boolean') return null;
			const changes = diff(
				[
					['access', 'Allow AI access', onOff],
					['changes', 'Allow changes', onOff]
				],
				before ?? { access: false, changes: false },
				after
			);
			return changes.length > 0 ? { action: 'Changed', what: 'AI access', changes } : null;
		}
		case 'link':
		case 'unlink':
			return e.action === 'link'
				? linkTold('Linked', after, names)
				: linkTold('Unlinked', before, names);
		case 'payment.changed':
			return before && after && paymentTold(before, after, names);
		case 'rate.set':
		case 'rate.removed': {
			const removed = e.action === 'rate.removed';
			const r = removed ? before : after;
			const from = dateText(r?.fromOn);
			if (!r || !from || !apy(r.rateBp)) return null;
			return amountOf(
				removed,
				{ what: 'Savings rate', kind: `From ${from}` },
				apy(before?.rateBp),
				apy(after?.rateBp)
			);
		}
		case 'interest.picked':
		case 'interest.cleared':
			if (!description) return null;
			return amountOf(
				e.action === 'interest.cleared',
				{ what: 'Interest payment' },
				text(before?.description),
				text(after?.description)
			);
		case 'interest.marked':
		case 'interest.unmarked': {
			const r = e.action === 'interest.marked' ? after : before;
			if (!r || !isInt(r.amountCents) || typeof r.interest !== 'boolean') return null;
			const on = dateText(r.postedOn);
			const yes = (v: unknown) => (typeof v === 'boolean' ? (v ? 'Yes' : 'No') : null);
			return {
				action: 'Changed',
				what: description ?? 'Transaction',
				kind: `${inCurrency(r.amountCents, r, exactMoney)}${on ? ` on ${on}` : ''}`,
				changes: [
					{ field: 'Counts as interest', from: yes(before?.interest), to: yes(after?.interest) }
				]
			};
		}
		case 'budget.amount': {
			const to = read(money, 'amountCents', after);
			if (!to) return null;
			const from = dateText(after?.fromOn);
			return {
				...setting('Spending Budget', read(money, 'amountCents', before), to),
				...(from ? { kind: `From ${from}` } : {})
			};
		}
		case 'budget.default':
			if (!after || !('defaultAccountId' in after)) return null;
			return setting(
				'Default paying account',
				read(account(names), 'defaultAccountId', before),
				read(account(names), 'defaultAccountId', after)
			);
		case 'pay.added':
		case 'pay.updated':
		case 'pay.removed':
			return payTold(e.action, before, after, names);
		case 'recurring.paidfrom': {
			const from = read(account(names), 'accountId', before);
			const to = read(account(names), 'accountId', after);
			if (!from && !to) return null;
			return {
				action: 'Changed',
				what: text((after ?? before)?.payee) ?? 'Bill',
				...(text((after ?? before)?.payee) ? { kind: 'Bill' } : {}),
				changes: [{ field: 'Paid from', from, to }]
			};
		}
		default:
			return null;
	}
}

/** One value that was added, changed, or removed. */
function amountOf(
	removed: boolean,
	about: { what: string; kind?: string },
	from: string | null,
	to: string | null
): Told {
	const field = about.what;
	if (removed) {
		return {
			action: 'Removed',
			...about,
			changes: [{ field, from: null, to: from }],
			values: true
		};
	}
	if (from === null) {
		return { action: 'Added', ...about, changes: [{ field, from: null, to }], values: true };
	}
	return { action: 'Changed', ...about, changes: [{ field, from, to }] };
}

// Changes no person made: the bank sync adds accounts, and myFi does the rest.
function whoMade(e: HistoryEntry, names: HistoryNames): string {
	if (e.actor) return names.people.get(e.actor.id) || e.actor.name || 'Someone';
	return e.action === 'account.created' ? 'Bank sync' : 'myFi';
}

function placeOf(e: HistoryEntry, names: HistoryNames): string {
	switch (e.source) {
		case 'group':
			return e.group?.name ?? 'Splits';
		case 'account':
			return e.account?.shownName ?? 'Account';
		case 'panel': {
			if (['pay.added', 'pay.updated', 'pay.removed'].includes(e.action)) return 'Income';
			const members = e.members ?? [];
			const mine = members.length === 1;
			return `Finance day, ${panelTitle({ mine, members }, names.selfId)}`;
		}
		case 'bill':
			return e.bill?.name ?? 'Bills';
		default:
			return 'Profile';
	}
}

/** One history entry as its line shows it. */
export function historyRow(e: HistoryEntry, names: HistoryNames): HistoryRow {
	const before = isRec(e.before) ? e.before : null;
	const after = isRec(e.after) ? e.after : null;
	const read = e.source === 'group' ? groupTold : accountTold;
	const told: Told = (billActions.has(e.action)
		? billTold(e.action, before, after, names)
		: read(e, before, after, names)) || {
		action: 'Changed',
		what: 'Other details',
		changes: []
	};
	return {
		...told,
		key: `${e.source}-${e.id}`,
		at: e.at,
		who: whoMade(e, names),
		ai: e.viaAi,
		place: placeOf(e, names)
	};
}

/**
 * The rows of a list of entries. A payment or a transfer is recorded on both
 * accounts it touches: where both are listed they make one row, which names
 * both places.
 */
export function historyRows(entries: HistoryEntry[], names: HistoryNames): HistoryRow[] {
	const out: HistoryRow[] = [];
	const links = new Map<string, HistoryRow>();
	for (const e of entries) {
		const row = historyRow(e, names);
		const r = ['link', 'payment.changed'].includes(e.action)
			? e.after
			: e.action === 'unlink'
				? e.before
				: null;
		if (e.source === 'account' && isRec(r) && isInt(r.transactionId)) {
			const id = `${e.at} ${e.action} ${String(r.kind)} ${r.transactionId}`;
			const first = links.get(id);
			if (first) {
				if (first.place !== row.place) first.place += `, ${row.place}`;
				continue;
			}
			links.set(id, row);
		}
		out.push(row);
	}
	return out;
}

/** An account's, a panel's, a profile's or a bill's own entry, as an entry of the whole history. */
export function withSource(
	e: AccountHistoryEntry,
	source: 'account' | 'panel' | 'profile' | 'bill',
	account?: HistoryEntry['account']
): HistoryEntry {
	return { ...e, source, ...(account ? { account } : {}) };
}

/** History rows under the day they were made on, in the order given. */
export function byDay(
	rows: HistoryRow[],
	now: Date = new Date()
): { day: string; rows: HistoryRow[] }[] {
	const today = formatDate(now.toISOString());
	const yesterday = formatDate(new Date(now.getTime() - 24 * 60 * 60 * 1000).toISOString());
	const out: { day: string; rows: HistoryRow[] }[] = [];
	for (const r of rows) {
		const on = formatDate(r.at);
		const day = on === today ? 'Today' : on === yesterday ? 'Yesterday' : on;
		const last = out[out.length - 1];
		if (last?.day === day) last.rows.push(r);
		else out.push({ day, rows: [r] });
	}
	return out;
}

function isEntryChange(e: HistoryEntry): boolean {
	return ['bill.created', 'bill.paid', 'bill.updated'].includes(e.action);
}

/** The month a split entry is in after a change, or null. */
function entryMonth(e: HistoryEntry): string | null {
	const recMonth = isRec(e.after) ? e.after.month : undefined;
	const month = typeof recMonth === 'string' && isMonth(recMonth) ? recMonth : e.month;
	return isMonth(month) ? month : null;
}

/**
 * What a line's name opens: a bill, at a due date when the line is about one, a split
 * transaction, or one payment of a group's month.
 */
export type HistoryLink =
	| { billId: number; due?: string }
	| { accountId: number; transactionId: number }
	| { entryId: number; groupId: number; month: string };

/**
 * The bill that a line is about, or null. The server names it on a group's entry,
 * and in the values of the account that a payer picked for it.
 */
function billOf(e: HistoryEntry): number | null {
	if (e.action === 'recurring.paidfrom') {
		const pick = e.after ?? e.before;
		return isRec(pick) && typeof pick.billId === 'number' ? pick.billId : null;
	}
	return e.bill?.id ?? e.billId ?? null;
}

/** The due date of its bill that a line is about, by the day it is scheduled on, or null. */
function dueOf(e: HistoryEntry): string | null {
	if (e.action !== 'bill.due' && e.action !== 'bill.dueremoved') return null;
	const r = e.after ?? e.before;
	return isRec(r) && typeof r.scheduledOn === 'string' ? r.scheduledOn : null;
}

/**
 * What each line's name opens, by the entry's key. Nothing for a month change,
 * or a bill or payment that is gone. A payment in a settled month links too: it
 * shows read-only. The month is the newest one seen for the payment among
 * entries, listed newest first: settling moves overdue ones to a later month, so
 * older lines name a month it has left.
 */
export function historyLinks(entries: HistoryEntry[]): Map<string, HistoryLink> {
	const out = new Map<string, HistoryLink>();
	const gone = new Set<string>();
	const latest = new Map<number, string>();
	for (const e of entries) {
		const key = `${e.source}-${e.id}`;
		const bill = billOf(e);
		if (bill != null) {
			if (e.action === 'bill.removed') gone.add(`bill-${bill}`);
			const due = dueOf(e);
			if (e.action === 'bill.dueremoved') gone.add(`due-${bill}-${due}`);
			if (gone.has(`bill-${bill}`)) continue;
			const opens = due != null && !gone.has(`due-${bill}-${due}`);
			out.set(key, opens ? { billId: bill, due } : { billId: bill });
			continue;
		}
		if (e.source !== 'group' || e.entryId == null || !e.group) continue;
		if (e.action === 'bill.deleted') gone.add(`entry-${e.entryId}`);
		if (!isEntryChange(e) || gone.has(`entry-${e.entryId}`)) continue;
		if (e.accountId != null && e.transactionId != null) {
			out.set(key, { accountId: e.accountId, transactionId: e.transactionId });
			continue;
		}
		const month = latest.get(e.entryId) ?? entryMonth(e);
		if (!month) continue;
		latest.set(e.entryId, month);
		out.set(key, { entryId: e.entryId, groupId: e.group.id, month });
	}
	return out;
}
