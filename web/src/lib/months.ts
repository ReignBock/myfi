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

/** "2026-11" becomes "November 2026". Anything else comes back unchanged. */
export function monthLabel(m: string): string {
	const match = /^(\d{4})-(\d{2})$/.exec(m);
	const name = match ? names[parseInt(match[2]!, 10) - 1] : undefined;
	return match && name ? `${name} ${match[1]}` : m;
}
