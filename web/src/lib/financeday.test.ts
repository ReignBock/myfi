import { describe, expect, it } from 'vitest';
import {
	financeDayFor,
	financeDaysError,
	nextFreeDay,
	ordinal,
	shortMonthNote
} from './financeday';

describe('financeDayFor', () => {
	const cases: [string, string, number[], string | null][] = [
		['mid month', '2026-12-10', [1, 15], '2026-12-01'],
		['due on a finance day', '2026-12-15', [1, 15], '2026-12-01'],
		['after the second day', '2026-12-16', [1, 15], '2026-12-15'],
		['due on the first', '2026-12-01', [1, 15], '2026-11-15'],
		['year boundary', '2027-01-01', [1, 15], '2026-12-15'],
		['31 clamps in February', '2026-03-01', [31], '2026-02-28'],
		['31 clamps in a leap February', '2028-03-01', [31], '2028-02-29'],
		['30 clamps in February', '2026-02-28', [30], '2026-01-30'],
		['unsorted days', '2026-12-10', [15, 1], '2026-12-01'],
		['no days', '2026-12-10', [], null],
		['not a date', 'nope', [1], null]
	];
	for (const [name, due, days, want] of cases) {
		it(name, () => {
			expect(financeDayFor(due, days)).toBe(want);
		});
	}
});

describe('financeDaysError', () => {
	it('accepts no days', () => {
		expect(financeDaysError([])).toBeNull();
	});
	it('accepts distinct days', () => {
		expect(financeDaysError([1, 15])).toBeNull();
	});
	it('rejects a duplicate', () => {
		expect(financeDaysError([1, 15, 1])).toBe('Each finance day can be chosen only once.');
	});
	it('accepts 29 to 31', () => {
		expect(financeDaysError([29, 30, 31])).toBeNull();
	});
	it('rejects a day outside 1 to 31', () => {
		expect(financeDaysError([0])).toBe('Choose days from 1 to 31.');
		expect(financeDaysError([32])).toBe('Choose days from 1 to 31.');
		expect(financeDaysError([1.5])).toBe('Choose days from 1 to 31.');
	});
});

describe('shortMonthNote', () => {
	const note = 'A finance day on the 29th, 30th, or 31st falls on the last day in shorter months.';
	it('is shown for 29 to 31', () => {
		expect(shortMonthNote([1, 29])).toBe(note);
		expect(shortMonthNote([30])).toBe(note);
		expect(shortMonthNote([31])).toBe(note);
	});
	it('is not shown up to 28', () => {
		expect(shortMonthNote([1, 15, 28])).toBeNull();
		expect(shortMonthNote([])).toBeNull();
	});
});

describe('nextFreeDay', () => {
	it('is the first day not chosen', () => {
		expect(nextFreeDay([])).toBe(1);
		expect(nextFreeDay([1])).toBe(2);
		expect(nextFreeDay([2, 1, 4])).toBe(3);
	});
	it('is null when every day is chosen', () => {
		expect(nextFreeDay(Array.from({ length: 31 }, (_, i) => i + 1))).toBeNull();
	});
});

describe('ordinal', () => {
	const cases: [number, string][] = [
		[1, '1st'],
		[2, '2nd'],
		[3, '3rd'],
		[4, '4th'],
		[11, '11th'],
		[12, '12th'],
		[13, '13th'],
		[21, '21st'],
		[22, '22nd'],
		[23, '23rd'],
		[31, '31st']
	];
	for (const [n, want] of cases) {
		it(String(n), () => {
			expect(ordinal(n)).toBe(want);
		});
	}
});
