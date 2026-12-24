// Display only. The server decides which finance day pays a due date.
// Dates are ISO YYYY-MM-DD strings with no time zone conversion.

const datePattern = /^(\d{4})-(\d{2})-(\d{2})$/;

function lastDayOf(year: number, month: number): number {
	return new Date(Date.UTC(year, month, 0)).getUTCDate();
}

function iso(year: number, month: number, day: number): string {
	return `${String(year).padStart(4, '0')}-${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`;
}

/**
 * The last finance day strictly before due, or null when days is empty or due
 * is not a date. Days 29 to 31 fall on the last day of a shorter month.
 */
export function financeDayFor(due: string, days: number[]): string | null {
	const match = datePattern.exec(due);
	if (!match || days.length === 0) return null;
	let year = parseInt(match[1]!, 10);
	let month = parseInt(match[2]!, 10);
	const sorted = [...days].sort((a, b) => b - a);
	for (let i = 0; i < 2; i++) {
		const last = lastDayOf(year, month);
		for (const day of sorted) {
			const candidate = iso(year, month, Math.min(day, last));
			if (candidate < due) return candidate;
		}
		month -= 1;
		if (month === 0) {
			month = 12;
			year -= 1;
		}
	}
	return null;
}

/** The first finance day strictly after on, or null when days is empty or on is not a date. */
export function nextFinanceDay(on: string, days: number[]): string | null {
	const match = datePattern.exec(on);
	if (!match || days.length === 0) return null;
	let year = parseInt(match[1]!, 10);
	let month = parseInt(match[2]!, 10);
	const sorted = [...days].sort((a, b) => a - b);
	for (;;) {
		const last = lastDayOf(year, month);
		for (const day of sorted) {
			const candidate = iso(year, month, Math.min(day, last));
			if (candidate > on) return candidate;
		}
		month += 1;
		if (month === 13) {
			month = 1;
			year += 1;
		}
	}
}

/** The problem with a set of finance days, or null when it can be saved. */
export function financeDaysError(days: number[]): string | null {
	if (days.some((d) => !Number.isInteger(d) || d < 1 || d > 31)) return 'Choose days from 1 to 31.';
	if (new Set(days).size !== days.length) return 'Each finance day can be chosen only once.';
	return null;
}

/** The note for days 29 to 31, or null when no chosen day needs it. */
export function shortMonthNote(days: number[]): string | null {
	return days.some((d) => d >= 29)
		? 'A finance day on the 29th, 30th, or 31st falls on the last day in shorter months.'
		: null;
}

/** The first day of the month not yet chosen, or null when all 31 are. */
export function nextFreeDay(days: number[]): number | null {
	for (let d = 1; d <= 31; d++) {
		if (!days.includes(d)) return d;
	}
	return null;
}

/** A day of the month as "1st", "2nd", "11th", "22nd". */
export function ordinal(n: number): string {
	const teen = n % 100 >= 11 && n % 100 <= 13;
	const suffix = teen ? 'th' : ({ 1: 'st', 2: 'nd', 3: 'rd' } as Record<number, string>)[n % 10];
	return `${n}${suffix ?? 'th'}`;
}
