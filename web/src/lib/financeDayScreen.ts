// The finance-day screen: step titles, labels, settings forms, and the
// look-ahead line. Display only: the server works out every amount, and
// money stays in integer cents. Chart positions are pixels, not money.

import type { Fact } from './facts.ts';
import type { components } from './api/schema';
import { afterFinanceDayHelp, lowestPointHelp } from './help.ts';
import { formatCents, parseDollars } from './money.ts';
import { ordinal } from './financeday.ts';
import { formatDate } from './dates.svelte.ts';
import { money, type FigureData } from './accountFigures.ts';

type LookAhead = components['schemas']['LookAhead'];
type LookAheadItem = components['schemas']['LookAheadItem'];
type PaySchedule = components['schemas']['PaySchedule'];
type PaySourceInput = components['schemas']['PaySourceInput'];

/** "Dec 4 to Dec 17", with "so far" while the period runs. */
export function periodText(start: string, end: string, running = false): string {
	return `${formatDate(start)} to ${formatDate(end)}${running ? ', so far' : ''}`;
}

/** The words shown next to a value that is predicted or has not happened yet. */
export function flags(v: { predicted?: boolean; expected?: boolean }): ('Estimate' | 'Expected')[] {
	const out: ('Estimate' | 'Expected')[] = [];
	if (v.predicted) out.push('Estimate');
	if (v.expected) out.push('Expected');
	return out;
}

/** The lowest point: "$318 on Aug 2: Car insurance". */
export function lowestText(p: { on: string; balanceCents: number; cause?: string }): string {
	const base = `${formatCents(p.balanceCents)} on ${formatDate(p.on)}`;
	return p.cause ? `${base}: ${p.cause}` : base;
}

/** Personal, or the other people who see a shared panel. */
export function panelTitle(
	p: { mine: boolean; members: { id: number; name: string }[] },
	selfId: number | undefined
): string {
	if (p.mine) return 'Personal';
	const names = p.members.filter((m) => m.id !== selfId).map((m) => m.name);
	if (names.length <= 1) return `Shared with ${names[0] ?? 'others'}`;
	return `Shared with ${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

/** A Spending Budget as typed: dollars, or 0 for none to spend. */
export function spendingInput(s: string): { cents: number } | { error: string } {
	const t = s.trim();
	if (t === '') return { error: 'Enter a Spending Budget, or 0.' };
	if (/^\$?(0+(\.0{0,2})?|\.0{1,2})$/.test(t)) return { cents: 0 };
	return parseDollars(t);
}

/**
 * Whether an item of step 3 is paid. A split bill of another group (no
 * bill named) shows only its name, date and amount.
 */
export function payStatus(item: {
	kind: 'due' | 'bill' | 'expected' | 'matched';
	covered: boolean;
	overdue: boolean;
	bill?: unknown;
}): 'Covered' | 'Overdue' | 'Not covered' | null {
	if (item.kind === 'bill' && item.bill == null) return null;
	if (item.covered) return 'Covered';
	if (item.overdue) return 'Overdue';
	return 'Not covered';
}

/**
 * The note on the Spending Budget row: what the budget is and what is left of
 * it, or how far over it the spending went.
 */
export function budgetNote(spentCents: number, budgetCents: number | null | undefined): string {
	if (budgetCents == null) return 'Not set';
	const left = budgetCents - spentCents;
	return `of ${formatCents(budgetCents)}, ${left < 0 ? `${formatCents(-left)} over` : `${formatCents(left)} left`}`;
}

/** A pay source's schedule in words. */
export function scheduleText(p: {
	schedule: PaySchedule;
	day1?: number;
	day2?: number;
	startOn: string;
	stoppedOn?: string;
}): string {
	let text: string;
	switch (p.schedule) {
		case 'weekly':
			text = 'Every week';
			break;
		case 'biweekly':
			text = 'Every two weeks';
			break;
		case 'semimonthly':
			text = `On the ${ordinal(p.day1 ?? 1)} and ${ordinal(p.day2 ?? 15)}`;
			break;
		case 'monthly':
			text = `On the ${ordinal(p.day1 ?? 1)}`;
			break;
	}
	text += ` from ${formatDate(p.startOn)}`;
	return p.stoppedOn ? `${text}, until ${formatDate(p.stoppedOn)}` : text;
}

export const scheduleLabels: Record<PaySchedule, string> = {
	weekly: 'Every week',
	biweekly: 'Every two weeks',
	semimonthly: 'Twice a month',
	monthly: 'Once a month'
};

export type PaySourceForm = {
	accountId: number | null;
	name: string;
	amount: string;
	schedule: PaySchedule;
	day1: string;
	day2: string;
	startOn: string;
	stoppedOn: string;
};

function dayOf(s: string): number | null {
	const t = s.trim();
	if (!/^\d{1,2}$/.test(t)) return null;
	const n = parseInt(t, 10);
	return n >= 1 && n <= 31 ? n : null;
}

/** The request for a pay source, or a message for each field that is wrong. */
export function paySourceInput(
	f: PaySourceForm
): { accountId: number; input: PaySourceInput } | { errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	if (f.accountId == null) errors.accountId = 'Choose the account the pay arrives in.';
	const name = f.name.trim();
	if (name === '') errors.name = 'Enter a name.';
	const amount = parseDollars(f.amount);
	if ('error' in amount) errors.amount = amount.error;
	let day1: number | null = null;
	let day2: number | null = null;
	if (f.schedule === 'monthly' || f.schedule === 'semimonthly') {
		day1 = dayOf(f.day1);
		if (day1 == null) errors.day1 = 'Choose a day from 1 to 31.';
	}
	if (f.schedule === 'semimonthly') {
		day2 = dayOf(f.day2);
		if (day2 == null) errors.day2 = 'Choose a day from 1 to 31.';
		else if (day2 === day1) errors.day2 = 'Choose a different second day.';
	}
	if (f.startOn === '') errors.startOn = 'Enter the first pay date.';
	else if (f.stoppedOn !== '' && f.stoppedOn <= f.startOn)
		errors.stoppedOn = 'The last day must be after the first pay date.';
	if (Object.keys(errors).length > 0 || 'error' in amount || f.accountId == null) {
		return { errors };
	}
	return {
		accountId: f.accountId,
		input: {
			name,
			amountCents: amount.cents,
			schedule: f.schedule,
			...(day1 != null ? { day1 } : {}),
			...(day2 != null ? { day2 } : {}),
			startOn: f.startOn,
			...(f.stoppedOn !== '' ? { stoppedOn: f.stoppedOn } : {})
		}
	};
}

/**
 * The form a 422 field goes on. A field the form does not show goes to
 * `top`, the message above the buttons.
 */
export function payFormField(serverField: string | undefined): string {
	switch (serverField) {
		case 'amountCents':
			return 'amount';
		case 'name':
		case 'day1':
		case 'day2':
		case 'startOn':
		case 'stoppedOn':
			return serverField;
		default:
			return 'top';
	}
}

/** The look-ahead's line choices: all accounts, then each account's line. */
export function lineChoices(
	la: Pick<LookAhead, 'accounts'>,
	accounts: { id: number; shownName: string }[]
): { value: string; label: string }[] {
	return [
		{ value: 'all', label: 'All accounts' },
		...la.accounts.map((l) => ({
			value: String(l.accountId),
			label:
				l.accountId === 0
					? 'No checking or savings account'
					: (accounts.find((a) => a.id === l.accountId)?.shownName ?? 'Account')
		}))
	];
}

type Line = Pick<LookAhead, 'points' | 'lowest'>;

/** The chosen line: the combined one, or one account's. */
export function lineOf(la: LookAhead, choice: string): Line {
	const one = la.accounts.find((l) => String(l.accountId) === choice);
	return one ?? { points: la.points, lowest: la.lowest };
}

/**
 * The items behind one point. Only the combined line carries them; an
 * account's line keeps the ones on that account.
 */
export function pointItems(la: LookAhead, choice: string, on: string): LookAheadItem[] {
	const items = la.points.find((p) => p.on === on)?.items ?? [];
	return choice === 'all' ? items : items.filter((i) => String(i.accountId) === choice);
}

function dayNumber(d: string): number {
	return (
		Date.UTC(Number(d.slice(0, 4)), Number(d.slice(5, 7)) - 1, Number(d.slice(8, 10))) / 86_400_000
	);
}

const round = (n: number) => Math.round(n * 10) / 10;

type Pt = { on: string; balanceCents: number };

/**
 * The line's geometry in a width by height box with pad around the plot.
 * Dates are evenly spaced by day. The y range always holds zero. The line
 * passes through the lowest point, which may fall between finance days.
 */
export function chart(
	points: Pt[],
	lowest: Pt,
	size: { width: number; height: number; pad: number }
): {
	path: string;
	dots: { on: string; x: number; y: number }[];
	low: { x: number; y: number };
	zeroY: number;
} {
	const all = [...points];
	if (!all.some((p) => p.on === lowest.on)) all.push(lowest);
	all.sort((a, b) => (a.on < b.on ? -1 : a.on > b.on ? 1 : 0));
	const first = dayNumber(all[0]!.on);
	const span = dayNumber(all[all.length - 1]!.on) - first;
	const balances = all.map((p) => p.balanceCents);
	let top = Math.max(0, ...balances);
	let bottom = Math.min(0, ...balances);
	if (top === bottom) {
		top += 1;
		bottom -= 1;
	}
	const w = size.width - 2 * size.pad;
	const h = size.height - 2 * size.pad;
	const x = (on: string) =>
		round(span === 0 ? size.width / 2 : size.pad + (w * (dayNumber(on) - first)) / span);
	const y = (c: number) => round(size.pad + (h * (top - c)) / (top - bottom));
	return {
		path: all.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(p.on)} ${y(p.balanceCents)}`).join(' '),
		dots: points.map((p) => ({ on: p.on, x: x(p.on), y: y(p.balanceCents) })),
		low: { x: x(lowest.on), y: y(lowest.balanceCents) },
		zeroY: y(0)
	};
}

/**
 * A panel's figures on the upcoming finance day: the balance expected that
 * day, and what is left to pay from then on. Amounts not known yet are not in
 * the total, and its note counts them.
 */
export function upcomingFigures(u: components['schemas']['UpcomingDay']): FigureData[] {
	const balance: FigureData = {
		label: `Balance on ${formatDate(u.balance.on)}`,
		value: money(u.balance.balanceCents),
		// Items due that day are also in the list to pay.
		note: "After that day's pay, bills and Spending Budget"
	};
	const balanceTag = flags(u.balance)[0];
	if (balanceTag) balance.tag = balanceTag;
	const toPay: FigureData = { label: 'To pay', value: money(u.toPayCents) };
	const payTag = flags(u)[0];
	if (payTag) toPay.tag = payTag;
	if (u.unknownCount > 0) {
		toPay.note = `Plus ${u.unknownCount} ${u.unknownCount === 1 ? 'amount' : 'amounts'} not known yet`;
	}
	return [balance, toPay];
}

/**
 * The In row of a finance day: what arrived, plus the pay still expected on
 * the upcoming one, with a note for that part.
 */
export function moneyIn(
	inCents: number,
	upcoming?: { payCents: number }
): { cents: number; note?: string } {
	const expected = upcoming?.payCents ?? 0;
	if (expected === 0) return { cents: inCents };
	return { cents: inCents + expected, note: `${formatCents(expected)} still expected` };
}

/**
 * The facts under a late pay prompt: its amount and account, and whether the
 * balances stopped counting it. A deposit that may be it is in the balance.
 */
export function latePayFacts(
	l: { amountCents: number; expected: boolean; deposits: unknown[] },
	account: Fact
): Fact[] {
	const facts: Fact[] = [formatCents(l.amountCents), account];
	if (!l.expected && l.deposits.length === 0) facts.push('No longer counted in the balance');
	return facts;
}

/** Each panel as a tab: Personal, or its members' ids joined, named by panelTitle. */
export function panelTabs(
	panels: { mine: boolean; members: { id: number; name: string }[] }[],
	selfId: number | undefined
): { id: string; label: string }[] {
	return panels.map((p) => ({
		id: p.mine ? 'mine' : p.members.map((m) => m.id).join('-'),
		label: panelTitle(p, selfId)
	}));
}

/**
 * A panel's figures: the balance once everything to pay before the next
 * finance day is paid, and the look-ahead's lowest point, with its day and cause. None on
 * a past finance day, which has no look-ahead. A figure carries one tag:
 * Estimate, else Expected.
 */
export function panelFigures(l: LookAhead | undefined): FigureData[] {
	if (!l) return [];
	const lowest: FigureData = {
		label: 'Lowest point',
		value: money(l.lowest.balanceCents),
		help: lowestPointHelp(l.lowest.balanceCents),
		note: l.lowest.cause ? `${formatDate(l.lowest.on)}: ${l.lowest.cause}` : formatDate(l.lowest.on)
	};
	const lowTag = flags(l.lowest)[0];
	if (lowTag) lowest.tag = lowTag;
	const after: FigureData = {
		label: 'After this finance day',
		value: money(l.after.balanceCents),
		help: afterFinanceDayHelp
	};
	const afterTag = flags(l.after)[0];
	if (afterTag) after.tag = afterTag;
	return [after, lowest];
}
