// Every date and time the app shows comes from this module. Each person picks
// a date format and a clock on Profile; /me returns them, and loadMe applies
// them here. Times use the install time zone from /me.

export type DateFormat = 'mdy-short' | 'dmy-short' | 'mdy-slash' | 'dmy-slash' | 'iso';
export type Clock = '12h' | '24h';

export interface DateSettings {
	dateFormat: DateFormat;
	clock: Clock;
}

/** The date formats a person can pick, the default first, shown for December 17, 2026. */
export const dateFormats: { value: DateFormat; label: string }[] = [
	{ value: 'mdy-short', label: 'Dec 17, 2026' },
	{ value: 'dmy-short', label: '17 Dec 2026' },
	{ value: 'mdy-slash', label: '12/17/2026' },
	{ value: 'dmy-slash', label: '17/12/2026' },
	{ value: 'iso', label: '2026-12-17' }
];

/** The clocks a person can pick, the default first. */
export const clocks: { value: Clock; label: string }[] = [
	{ value: '12h', label: '12-hour (12:55 AM)' },
	{ value: '24h', label: '24-hour (00:55)' }
];

export const defaultDateSettings: DateSettings = { dateFormat: 'mdy-short', clock: '12h' };

// The settings every format below reads. Without a time zone, times use the
// device's.
const current = $state<DateSettings & { timeZone: string | undefined }>({
	...defaultDateSettings,
	timeZone: undefined
});

/** The settings in use now. */
export function dateSettings(): DateSettings {
	return { dateFormat: current.dateFormat, clock: current.clock };
}

/** Uses these settings from now on. A value it does not know keeps the default. */
export function applyDateSettings(s: Partial<DateSettings>, timeZone?: string): void {
	current.dateFormat = dateFormats.some((f) => f.value === s.dateFormat)
		? (s.dateFormat as DateFormat)
		: defaultDateSettings.dateFormat;
	current.clock = clocks.some((c) => c.value === s.clock)
		? (s.clock as Clock)
		: defaultDateSettings.clock;
	if (timeZone !== undefined) current.timeZone = timeZone;
}

const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

function pad(n: number): string {
	return String(n).padStart(2, '0');
}

function dayText(y: number, m: number, d: number, f: DateFormat): string {
	switch (f) {
		case 'dmy-short':
			return `${d} ${months[m - 1]} ${y}`;
		case 'mdy-slash':
			return `${pad(m)}/${pad(d)}/${y}`;
		case 'dmy-slash':
			return `${pad(d)}/${pad(m)}/${y}`;
		case 'iso':
			return `${y}-${pad(m)}-${pad(d)}`;
		default:
			return `${months[m - 1]} ${d}, ${y}`;
	}
}

function timeText(h: number, min: number, c: Clock): string {
	if (c === '24h') return `${pad(h)}:${pad(min)}`;
	return `${h % 12 || 12}:${pad(min)} ${h < 12 ? 'AM' : 'PM'}`;
}

const datePattern = /^(\d{4})-(\d{2})-(\d{2})$/;

function parseDate(s: string): { y: number; m: number; d: number } | null {
	const match = datePattern.exec(s);
	if (!match) return null;
	const y = parseInt(match[1]!, 10);
	const m = parseInt(match[2]!, 10);
	const d = parseInt(match[3]!, 10);
	if (m < 1 || m > 12 || d < 1 || d > new Date(Date.UTC(y, m, 0)).getUTCDate()) return null;
	return { y, m, d };
}

function zoneFormat(timeZone: string | undefined): Intl.DateTimeFormat {
	const opts: Intl.DateTimeFormatOptions = {
		year: 'numeric',
		month: 'numeric',
		day: 'numeric',
		hour: 'numeric',
		minute: 'numeric',
		hourCycle: 'h23'
	};
	try {
		return new Intl.DateTimeFormat('en-US', { ...opts, timeZone });
	} catch {
		return new Intl.DateTimeFormat('en-US', { ...opts, timeZone: 'UTC' });
	}
}

// An instant's date and clock time in the time zone.
function zoned(t: Date, timeZone: string | undefined) {
	const parts: Record<string, number> = {};
	for (const p of zoneFormat(timeZone).formatToParts(t)) {
		if (p.type !== 'literal') parts[p.type] = parseInt(p.value, 10);
	}
	return {
		y: parts.year!,
		m: parts.month!,
		d: parts.day!,
		h: parts.hour! % 24,
		min: parts.minute!
	};
}

function instant(t: string | Date): Date | null {
	const d = typeof t === 'string' ? new Date(t) : t;
	return Number.isNaN(d.getTime()) ? null : d;
}

/**
 * A date in the person's format: "2026-12-17" becomes "Dec 17, 2026" by
 * default. An instant ("2026-12-17T06:55:00Z") shows its date in the install
 * time zone. Anything else comes back unchanged.
 */
export function formatDate(d: string): string {
	const p = parseDate(d);
	if (p) return dayText(p.y, p.m, p.d, current.dateFormat);
	if (!d.includes('T')) return d;
	const t = instant(d);
	if (!t) return d;
	const z = zoned(t, current.timeZone);
	return dayText(z.y, z.m, z.d, current.dateFormat);
}

/** An instant's time in the install time zone, on the person's clock: "12:55 AM" or "00:55". */
export function formatTime(t: string | Date): string {
	const at = instant(t);
	if (!at) return typeof t === 'string' ? t : '';
	const z = zoned(at, current.timeZone);
	return timeText(z.h, z.min, current.clock);
}

/** An instant's date and time in the install time zone: "Dec 17, 2026, 12:55 AM" by default. */
export function formatDateTime(t: string | Date): string {
	const at = instant(t);
	if (!at) return typeof t === 'string' ? t : '';
	const z = zoned(at, current.timeZone);
	return `${dayText(z.y, z.m, z.d, current.dateFormat)}, ${timeText(z.h, z.min, current.clock)}`;
}
