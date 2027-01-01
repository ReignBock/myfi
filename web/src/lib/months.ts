const names = [
	'January',
	'February',
	'March',
	'April',
	'May',
	'June',
	'July',
	'August',
	'September',
	'October',
	'November',
	'December'
];

const monthPattern = /^(\d{4})-(0[1-9]|1[0-2])$/;

/** Whether s is a month written YYYY-MM. */
export function isMonth(s: string | null | undefined): s is string {
	return !!s && monthPattern.test(s);
}

/** "2026-11" becomes "November 2026". Anything else comes back unchanged. */
export function monthLabel(m: string): string {
	const match = /^(\d{4})-(\d{2})$/.exec(m);
	const name = match ? names[parseInt(match[2]!, 10) - 1] : undefined;
	return match && name ? `${name} ${match[1]}` : m;
}

/** "2026-11" becomes "November". Anything else comes back unchanged. */
export function monthName(m: string): string {
	const match = monthPattern.exec(m);
	return match ? names[parseInt(match[2]!, 10) - 1]! : m;
}

/** "2026-11" becomes "Nov". Anything else comes back unchanged. */
export function monthShort(m: string): string {
	const name = monthName(m);
	return name === m ? m : name.slice(0, 3);
}

/** "2047-03-01" becomes "Mar 2047". */
export function monthYear(d: string): string {
	return `${monthShort(d.slice(0, 7))} ${d.slice(0, 4)}`;
}

/** The month after m: "2026-12" becomes "2027-01". */
export function nextMonth(m: string): string {
	const match = monthPattern.exec(m);
	if (!match) return m;
	const y = parseInt(match[1]!, 10);
	const n = parseInt(match[2]!, 10);
	return n === 12 ? `${y + 1}-01` : `${y}-${String(n + 1).padStart(2, '0')}`;
}

/** The month before m: "2027-01" becomes "2026-12". */
export function previousMonth(m: string): string {
	const match = monthPattern.exec(m);
	if (!match) return m;
	const y = parseInt(match[1]!, 10);
	const n = parseInt(match[2]!, 10);
	return n === 1 ? `${y - 1}-12` : `${y}-${String(n - 1).padStart(2, '0')}`;
}
