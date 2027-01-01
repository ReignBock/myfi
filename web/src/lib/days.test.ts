import { describe, expect, it } from 'vitest';
import { addDays, addMonths, daysBetween, isoDate } from './days';

describe('isoDate', () => {
	it('fills the month and the day to two digits', () => {
		expect(isoDate(2026, 3, 1)).toBe('2026-03-01');
		expect(isoDate(2026, 12, 31)).toBe('2026-12-31');
	});
});

describe('addDays', () => {
	it.each([
		['2026-12-14', -1, '2026-12-13'],
		['2026-03-01', -1, '2026-02-28'],
		['2028-03-01', -1, '2028-02-29'],
		['2027-01-01', -1, '2026-12-31'],
		['2026-12-31', 1, '2027-01-01'],
		['2026-03-07', 2, '2026-03-09'],
		['2026-05-05', 0, '2026-05-05']
	])('%s and %i days is %s', (day, n, want) => {
		expect(addDays(day, n)).toBe(want);
	});
});

describe('addMonths', () => {
	it.each([
		['2026-12-15', 12, '2027-12-15'],
		['2026-12-15', -24, '2024-12-15'],
		['2027-01-31', 1, '2027-03-03']
	])('%s and %i months is %s', (day, n, want) => {
		expect(addMonths(day, n)).toBe(want);
	});
});

describe('daysBetween', () => {
	it('counts calendar days across months and years', () => {
		expect(daysBetween('2025-01-15', '2028-01-15')).toBe(1095);
		expect(daysBetween('2027-10-15', '2028-01-15')).toBe(92);
		expect(daysBetween('2027-10-15', '2027-10-15')).toBe(0);
	});
});
