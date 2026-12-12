import { describe, expect, it } from 'vitest';
import { formatBp, formatCents, parseDollars, parsePercent } from './money';

describe('parseDollars', () => {
	it.each([
		['5000', 500000],
		['$1,234.5', 123450],
		['1234.', 123400],
		[' 12 ', 1200],
		['.5', 50],
		['0.01', 1],
		['999999999.99', 99_999_999_999]
	])('%j is %i cents', (s, cents) => {
		expect(parseDollars(s)).toEqual({ cents });
	});
	it.each([
		'',
		'-3',
		'1.234',
		'1e3',
		'12,34',
		'0',
		'0.00',
		'1000000000',
		'1000000000.00',
		'abc',
		'$',
		'.'
	])('%j is an error', (s) => {
		const r = parseDollars(s);
		expect(r).toHaveProperty('error');
		expect((r as { error: string }).error).toMatch(/\.$/);
	});
});

describe('formatCents', () => {
	it.each([
		[523400, '$5,234'],
		[21250, '$212.50'],
		[-1, '-$0.01'],
		[0, '$0'],
		[5, '$0.05'],
		[100000000, '$1,000,000'],
		[-123456, '-$1,234.56']
	])('%i is %s', (c, s) => {
		expect(formatCents(c)).toBe(s);
	});
});

describe('parsePercent', () => {
	it.each([
		['50', 5000],
		['33.33', 3333],
		['12.5', 1250],
		['0', 0],
		['100', 10000],
		['100.00', 10000],
		[' 7% ', 700]
	])('%j is %i bp', (s, bp) => {
		expect(parsePercent(s)).toEqual({ bp });
	});
	it.each(['33.333', '101', '100.01', '-1', '', 'x', '1e1'])('%j is an error', (s) => {
		expect(parsePercent(s)).toHaveProperty('error');
	});
});

describe('formatBp', () => {
	it.each([
		[5000, '50%'],
		[3333, '33.33%'],
		[1250, '12.5%'],
		[0, '0%'],
		[10000, '100%']
	])('%i is %s', (bp, s) => {
		expect(formatBp(bp)).toBe(s);
	});
});
