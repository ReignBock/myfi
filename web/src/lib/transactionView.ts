// How an account's transactions are listed: so many a page, one month, or
// one finance day. The way and the count are kept on this device; a month or
// finance day always opens on the current one.

import type { HelpPart } from './account.ts';
import { financeDayFor, nextFinanceDay } from './financeday.ts';
import { nextMonth } from './months.ts';

export type ViewBy = 'count' | 'month' | 'financeDay';

export const viewNames: Record<ViewBy, string> = {
	count: 'Count',
	month: 'Month',
	financeDay: 'Finance Day'
};

export const viewHelp: Record<ViewBy, HelpPart[]> = {
	count: [{ text: 'Shows the newest transactions first, as many per page as you choose.' }],
	month: [{ text: 'Shows the transactions of one month, starting with the current month.' }],
	financeDay: [
		{
			text: 'Shows the transactions from a finance day to the day before the next one, starting with the current finance day.'
		}
	]
};

export const defaultCount = 20;
export const maxCount = 100;

/** The typed count per page, or null when it is not a whole number from 1 to 100. */
export function parseCount(s: string): number | null {
	if (!/^\d{1,3}$/.test(s.trim())) return null;
	const n = parseInt(s, 10);
	return n >= 1 && n <= maxCount ? n : null;
}

/** The day n days after an ISO date. */
export function dayAfter(on: string, n: number): string {
	const d = new Date(`${on}T00:00:00Z`);
	d.setUTCDate(d.getUTCDate() + n);
	return d.toISOString().slice(0, 10);
}

export type Period = {
	/** The month (YYYY-MM) or finance day shown. */
	key: string;
	since: string;
	until: string;
	earlier: string;
	later: string;
	current: boolean;
};

/** One month of transactions: key's, or the current month. */
export function monthPeriod(key: string | null, today: string): Period {
	const now = today.slice(0, 7);
	const m = key ?? now;
	const since = `${m}-01`;
	const later = nextMonth(m);
	return {
		key: m,
		since,
		until: dayAfter(`${later}-01`, -1),
		earlier: dayAfter(since, -1).slice(0, 7),
		later,
		current: m === now
	};
}

/** One finance day's transactions: key's, or the current one's. Null without finance days. */
export function financeDayPeriod(key: string | null, today: string, days: number[]): Period | null {
	const now = financeDayFor(dayAfter(today, 1), days);
	const on = key ?? now;
	if (!on || !now) return null;
	const later = nextFinanceDay(on, days)!;
	return {
		key: on,
		since: on,
		until: dayAfter(later, -1),
		earlier: financeDayFor(on, days)!,
		later,
		current: on === now
	};
}

const storageKey = 'myfi.transactions';

/** The way and count stored on this device, or Count and 20. */
export function loadView(): { by: ViewBy; count: number } {
	try {
		const v = JSON.parse(localStorage.getItem(storageKey) ?? '{}') as {
			by?: unknown;
			count?: unknown;
		} | null;
		return {
			by: v?.by === 'month' || v?.by === 'financeDay' ? v.by : 'count',
			count: parseCount(String(v?.count)) ?? defaultCount
		};
	} catch {
		return { by: 'count', count: defaultCount };
	}
}

export function saveView(v: { by: ViewBy; count: number }): void {
	try {
		localStorage.setItem(storageKey, JSON.stringify(v));
	} catch {
		// Storage can be blocked. The choice then lasts until the page closes.
	}
}
