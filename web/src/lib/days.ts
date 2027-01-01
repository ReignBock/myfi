// Days as the API sends them, YYYY-MM-DD, without a time zone.

const dayMs = 86_400_000;

function utc(day: string, months = 0): number {
	const [y, m, d] = day.split('-').map(Number) as [number, number, number];
	return Date.UTC(y, m - 1 + months, d);
}

function fromUtc(ms: number): string {
	return new Date(ms).toISOString().slice(0, 10);
}

/** A year, a month from 1 and a day as an ISO day: "2026-03-01". */
export function isoDate(y: number, m: number, d: number): string {
	return `${y}-${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`;
}

/** The day n days after an ISO day, or before it when n is negative. */
export function addDays(day: string, n: number): string {
	return fromUtc(utc(day) + n * dayMs);
}

/**
 * The same day n months later, or earlier when n is negative. It works as Go's
 * AddDate does: a day past the end of the month rolls into the next one.
 */
export function addMonths(day: string, n: number): string {
	return fromUtc(utc(day, n));
}

/** Calendar days from one ISO day to another. */
export function daysBetween(from: string, to: string): number {
	return Math.round((utc(to) - utc(from)) / dayMs);
}
