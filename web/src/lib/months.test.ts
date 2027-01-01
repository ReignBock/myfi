import { describe, expect, it } from 'vitest';
import {
	isMonth,
	monthLabel,
	monthName,
	monthShort,
	monthYear,
	nextMonth,
	previousMonth
} from './months';

describe('monthLabel', () => {
	it('names the month and year', () => {
		expect(monthLabel('2026-11')).toBe('November 2026');
		expect(monthLabel('2027-01')).toBe('January 2027');
	});
	it('returns the input when it is not a month', () => {
		expect(monthLabel('nope')).toBe('nope');
		expect(monthLabel('2026-13')).toBe('2026-13');
	});
});

describe('isMonth', () => {
	it('accepts YYYY-MM only', () => {
		expect(isMonth('2026-11')).toBe(true);
		expect(isMonth('2026-13')).toBe(false);
		expect(isMonth('2026-1')).toBe(false);
		expect(isMonth(null)).toBe(false);
		expect(isMonth('')).toBe(false);
	});
});

describe('monthName and monthShort', () => {
	it('name the month without the year', () => {
		expect(monthName('2026-11')).toBe('November');
		expect(monthShort('2026-11')).toBe('Nov');
		expect(monthName('nope')).toBe('nope');
		expect(monthShort('nope')).toBe('nope');
	});
});

describe('nextMonth', () => {
	it('steps one month, across the year end', () => {
		expect(nextMonth('2026-11')).toBe('2026-12');
		expect(nextMonth('2026-12')).toBe('2027-01');
		expect(nextMonth('2026-09')).toBe('2026-10');
	});
});

describe('previousMonth', () => {
	it('steps back one month, across the year end', () => {
		expect(previousMonth('2026-12')).toBe('2026-11');
		expect(previousMonth('2027-01')).toBe('2026-12');
		expect(previousMonth('2026-10')).toBe('2026-09');
	});
});

describe('monthYear', () => {
	it('reads a date as its month and year', () => {
		expect(monthYear('2047-03-01')).toBe('Mar 2047');
	});
});
