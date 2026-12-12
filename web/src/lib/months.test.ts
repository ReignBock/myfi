import { describe, expect, it } from 'vitest';
import { monthLabel } from './months';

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
