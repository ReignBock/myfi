import { afterEach, describe, expect, it } from 'vitest';
import {
	applyDateSettings,
	dateFormats,
	dateSettings,
	defaultDateSettings,
	formatDate,
	formatDateTime,
	formatTime,
	type DateFormat
} from './dates.svelte.ts';

afterEach(() => applyDateSettings(defaultDateSettings, 'UTC'));

function use(dateFormat: DateFormat, clock: '12h' | '24h' = '12h') {
	applyDateSettings({ dateFormat, clock }, 'UTC');
}

describe('formatDate', () => {
	it('shows the five formats', () => {
		const want: Record<DateFormat, string> = {
			'mdy-short': 'Dec 17, 2026',
			'dmy-short': '17 Dec 2026',
			'mdy-slash': '12/17/2026',
			'dmy-slash': '17/12/2026',
			iso: '2026-12-17'
		};
		for (const f of dateFormats) {
			use(f.value);
			expect(formatDate('2026-12-17')).toBe(want[f.value]);
			// Each choice's label is the date it shows.
			expect(f.label).toBe(want[f.value]);
		}
	});

	it('pads a single-digit day and month only in the number formats', () => {
		const want: Record<DateFormat, string> = {
			'mdy-short': 'Jan 5, 2027',
			'dmy-short': '5 Jan 2027',
			'mdy-slash': '01/05/2027',
			'dmy-slash': '05/01/2027',
			iso: '2027-01-05'
		};
		for (const f of dateFormats) {
			use(f.value);
			expect(formatDate('2027-01-05')).toBe(want[f.value]);
		}
	});

	it('keeps the year at a year boundary', () => {
		use('mdy-short');
		expect(formatDate('2026-12-31')).toBe('Dec 31, 2026');
		expect(formatDate('2027-01-01')).toBe('Jan 1, 2027');
		use('dmy-slash');
		expect(formatDate('2026-12-31')).toBe('31/12/2026');
		expect(formatDate('2027-01-01')).toBe('01/01/2027');
	});

	it('defaults to Dec 17, 2026', () => {
		applyDateSettings({}, 'UTC');
		expect(dateSettings()).toEqual({ dateFormat: 'mdy-short', clock: '12h' });
		expect(formatDate('2026-12-17')).toBe('Dec 17, 2026');
	});

	it('keeps the default for a value it does not know', () => {
		applyDateSettings({ dateFormat: 'ymd' as DateFormat, clock: '13h' as '12h' }, 'UTC');
		expect(dateSettings()).toEqual(defaultDateSettings);
	});

	it('shows an instant on its date in the install time zone', () => {
		applyDateSettings({ dateFormat: 'iso', clock: '12h' }, 'America/Chicago');
		expect(formatDate('2027-01-01T03:00:00Z')).toBe('2026-12-31');
	});

	it('returns anything else unchanged', () => {
		expect(formatDate('')).toBe('');
		expect(formatDate('2026-13-01')).toBe('2026-13-01');
		expect(formatDate('2026-02-30')).toBe('2026-02-30');
		expect(formatDate('soon')).toBe('soon');
	});
});

describe('formatTime', () => {
	it('shows midnight and noon on both clocks', () => {
		use('mdy-short', '12h');
		expect(formatTime('2026-12-17T00:00:00Z')).toBe('12:00 AM');
		expect(formatTime('2026-12-17T12:00:00Z')).toBe('12:00 PM');
		expect(formatTime('2026-12-17T00:55:00Z')).toBe('12:55 AM');
		expect(formatTime('2026-12-17T13:05:00Z')).toBe('1:05 PM');
		use('mdy-short', '24h');
		expect(formatTime('2026-12-17T00:00:00Z')).toBe('00:00');
		expect(formatTime('2026-12-17T12:00:00Z')).toBe('12:00');
		expect(formatTime('2026-12-17T00:55:00Z')).toBe('00:55');
		expect(formatTime('2026-12-17T13:05:00Z')).toBe('13:05');
	});

	it('uses the install time zone', () => {
		applyDateSettings({ dateFormat: 'mdy-short', clock: '24h' }, 'America/Chicago');
		expect(formatTime(new Date('2026-12-17T06:55:00Z'))).toBe('00:55');
	});

	it('falls back to UTC for a time zone it does not know', () => {
		applyDateSettings({ dateFormat: 'mdy-short', clock: '24h' }, 'Nowhere/Else');
		expect(formatTime('2026-12-17T06:55:00Z')).toBe('06:55');
	});
});

describe('formatDateTime', () => {
	it('joins the date and the time', () => {
		applyDateSettings({ dateFormat: 'mdy-short', clock: '12h' }, 'America/Chicago');
		expect(formatDateTime('2026-12-17T06:55:00Z')).toBe('Dec 17, 2026, 12:55 AM');
		applyDateSettings({ dateFormat: 'dmy-short', clock: '24h' }, 'America/Chicago');
		expect(formatDateTime('2026-12-17T06:55:00Z')).toBe('17 Dec 2026, 00:55');
	});

	it('moves the date across a year boundary in the time zone', () => {
		applyDateSettings({ dateFormat: 'iso', clock: '24h' }, 'America/Chicago');
		expect(formatDateTime('2027-01-01T05:30:00Z')).toBe('2026-12-31, 23:30');
	});

	it('returns a time it cannot read unchanged', () => {
		expect(formatDateTime('not a time')).toBe('not a time');
	});
});
