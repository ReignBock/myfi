// Money is integer cents and percentages are basis points. Parsing reads the
// digit string. No floating point touches an amount.

/** The server's largest bill. The errors name no currency: the field shows its own. */
const maxCents = 99_999_999_999;

const moneyHint = 'Enter an amount like 12.50.';
const tooBig = 'The largest amount is 999,999,999.99.';
const percentHint = 'Enter a percentage from 0 to 100, like 33.33.';

function group(digits: string): string {
	return digits.replace(/\B(?=(\d{3})+$)/g, ',');
}

/** 523400 becomes "$5,234" and 21250 becomes "$212.50". */
export function formatCents(c: number): string {
	const abs = Math.abs(c);
	const dollars = Math.floor(abs / 100);
	const cents = abs % 100;
	const sign = c < 0 ? '-' : '';
	const frac = cents === 0 ? '' : '.' + String(cents).padStart(2, '0');
	return `${sign}$${group(String(dollars))}${frac}`;
}

/**
 * Cents in an account's currency. US dollars read as formatCents does;
 * another currency reads like "1,234.56 EUR", so it never looks like dollars.
 */
export function formatMoney(c: number, currency: string): string {
	if (currency === 'USD') return formatCents(c);
	const dollars = formatCents(c).replace('$', '');
	return `${dollars} ${currency}`;
}

/** A size of money with its cents always shown: -128400 becomes "$1,284.00". */
export function exactDollars(c: number): string {
	const abs = Math.abs(c);
	return `$${group(String(Math.floor(abs / 100)))}.${String(abs % 100).padStart(2, '0')}`;
}

/** The same in a currency: "$1,284.00", or "1,284.00 EUR". */
export function exactMoney(c: number, currency: string): string {
	const s = exactDollars(c);
	return currency === 'USD' ? s : `${s.replace('$', '')} ${currency}`;
}

/**
 * A figure's amount, always with cents so figures side by side read alike:
 * "$45.00", "-$12.50", or "1,234.56 EUR" in another currency.
 */
export function figureMoney(c: number, currency = 'USD'): string {
	return (c < 0 ? '-' : '') + exactMoney(c, currency);
}

/** The unit in the box of an amount: "$", or another currency's code. */
export function moneyUnit(currency: string): string {
	return currency === 'USD' ? '$' : currency;
}

/** Turns what a person typed into cents: "$1,234.5" is 123450. */
export function parseDollars(s: string): { cents: number } | { error: string } {
	const m = /^\$?(\d{1,3}(?:,\d{3})+|\d*)(?:\.(\d{0,2}))?$/.exec(s.trim());
	if (!m) return { error: moneyHint };
	const whole = (m[1] ?? '').replaceAll(',', '');
	const frac = m[2] ?? '';
	if (whole === '' && frac === '') return { error: moneyHint };
	// More than 11 digits is over the maximum already; this also keeps the
	// integer parse exact.
	if (whole.length > 11) return { error: tooBig };
	const cents = parseInt(whole || '0', 10) * 100 + parseInt(frac.padEnd(2, '0'), 10);
	if (cents < 1) return { error: 'The amount must be more than 0.' };
	if (cents > maxCents) return { error: tooBig };
	return { cents };
}

/**
 * A dollar amount as typed, with its cents filled in: "12" becomes "12.00"
 * and "12.5" becomes "12.50". A leading $ goes, since the field shows it.
 * Text that is not an amount stays as typed, for the form to name.
 */
export function withCents(s: string): string {
	const m = /^\$?(\d{1,3}(?:,\d{3})+|\d*)(?:\.(\d{0,2}))?$/.exec(s.trim());
	if (!m || !/\d/.test(s)) return s;
	return `${m[1] || '0'}.${(m[2] ?? '').padEnd(2, '0')}`;
}

/** As parseDollars, but $0 is an amount too: a payment some lenders allow. */
export function parseDollarsOrZero(s: string): { cents: number } | { error: string } {
	if (/^\$?0*(?:\.0{0,2})?$/.test(s.trim()) && /\d/.test(s)) return { cents: 0 };
	return parseDollars(s);
}

/** 5000 becomes "50%" and 3333 becomes "33.33%". */
export function formatBp(bp: number): string {
	const whole = Math.floor(bp / 100);
	const frac = String(bp % 100)
		.padStart(2, '0')
		.replace(/0+$/, '');
	return `${whole}${frac ? '.' + frac : ''}%`;
}

/** Turns "33.33" into 3333 basis points. Accepts 0 to 100 with up to two decimals. */
export function parsePercent(s: string): { bp: number } | { error: string } {
	const m = /^(\d{1,3})(?:\.(\d{0,2}))?%?$/.exec(s.trim());
	if (!m) return { error: percentHint };
	const bp = parseInt(m[1]!, 10) * 100 + parseInt((m[2] ?? '').padEnd(2, '0'), 10);
	if (bp > 10000) return { error: percentHint };
	return { bp };
}

/**
 * The actual amount minus the expected one, signed: "+$32" or "-$5". Null when
 * either is missing or they are equal.
 */
export function formatDifference(actual?: number | null, expected?: number | null): string | null {
	if (actual == null || expected == null || actual === expected) return null;
	const d = actual - expected;
	return d > 0 ? `+${formatCents(d)}` : formatCents(d);
}

/** Portions as a split: 5000 and 5000 become "50/50". */
export function formatSplit(portions: { bp: number }[]): string {
	return portions.map((p) => formatBp(p.bp).slice(0, -1)).join('/');
}

/** Cents as an amount field shows them: 21250 is "212.50" and 21200 is "212.00". */
export function centsToInput(c: number): string {
	return `${Math.floor(c / 100)}.${String(c % 100).padStart(2, '0')}`;
}
