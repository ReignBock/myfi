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
