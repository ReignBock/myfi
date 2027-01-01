import { describe, expect, it } from 'vitest';
import {
	centsToInput,
	exactDollars,
	exactMoney,
	figureMoney,
	formatBp,
	formatCents,
	formatDifference,
	formatMoney,
	formatSplit,
	moneyUnit,
	parseDollars,
	parseDollarsOrZero,
	parsePercent,
	withCents
} from './money';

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

describe('an amount that is refused', () => {
	it.each(['0', '1000000000'])('%j is refused in words that name no currency', (s) => {
		expect((parseDollars(s) as { error: string }).error).toMatch(/^[^$]+$/);
	});
});

describe('parseDollarsOrZero', () => {
	it.each([
		['0', 0],
		['0.00', 0],
		['$0', 0],
		['12.50', 1250]
	])('%j is %i cents', (s, cents) => {
		expect(parseDollarsOrZero(s)).toEqual({ cents });
	});
	it.each(['', '.', '$', '$.', '-1', 'abc', '1000000000'])('%j is an error', (s) => {
		expect(parseDollarsOrZero(s)).toHaveProperty('error');
	});
});

describe('withCents', () => {
	it.each([
		['12', '12.00'],
		['12.5', '12.50'],
		['12.', '12.00'],
		['.5', '0.50'],
		['12.34', '12.34'],
		['$1,500', '1,500.00'],
		[' 7 ', '7.00'],
		['0', '0.00']
	])('%j becomes %j', (s, out) => {
		expect(withCents(s)).toBe(out);
	});
	it.each(['', '  ', 'abc', '1.234', '12,34', '-3', '.'])('%j stays as typed', (s) => {
		expect(withCents(s)).toBe(s);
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

describe('formatDifference', () => {
	it('signs the actual minus the expected', () => {
		expect(formatDifference(21200, 18000)).toBe('+$32');
		expect(formatDifference(17500, 18000)).toBe('-$5');
		expect(formatDifference(18001, 18000)).toBe('+$0.01');
	});
	it('is null when an amount is missing or they match', () => {
		expect(formatDifference(18000, 18000)).toBeNull();
		expect(formatDifference(undefined, 18000)).toBeNull();
		expect(formatDifference(18000, undefined)).toBeNull();
	});
});

describe('formatSplit', () => {
	it('joins the percentages without the sign', () => {
		expect(formatSplit([{ bp: 5000 }, { bp: 5000 }])).toBe('50/50');
		expect(formatSplit([{ bp: 3333 }, { bp: 3333 }, { bp: 3334 }])).toBe('33.33/33.33/33.34');
		expect(formatSplit([{ bp: 10000 }, { bp: 0 }])).toBe('100/0');
	});
});

describe('centsToInput', () => {
	it('gives text that parseDollars reads back', () => {
		for (const cents of [5, 100, 13840, 123456789])
			expect(parseDollars(centsToInput(cents))).toEqual({ cents });
		expect(centsToInput(13840)).toBe('138.40');
	});
});

describe('exactMoney', () => {
	it('shows the cents and the currency, without a sign', () => {
		expect(exactMoney(-128400, 'USD')).toBe('$1,284.00');
		expect(exactMoney(128400, 'EUR')).toBe('1,284.00 EUR');
	});
});

describe('figureMoney', () => {
	it('shows the sign and the cents', () => {
		expect(figureMoney(4500)).toBe('$45.00');
		expect(figureMoney(-1250)).toBe('-$12.50');
		expect(figureMoney(-123456, 'EUR')).toBe('-1,234.56 EUR');
	});
});

describe('exactDollars', () => {
	it('always shows cents, and drops the sign', () => {
		expect(exactDollars(128400)).toBe('$1,284.00');
		expect(exactDollars(-4530)).toBe('$45.30');
		expect(exactDollars(5)).toBe('$0.05');
	});
});

describe('formatMoney', () => {
	it('shows US dollars as formatCents does', () => {
		expect(formatMoney(642018, 'USD')).toBe('$6,420.18');
		expect(formatMoney(-128410, 'USD')).toBe('-$1,284.10');
	});
	it('shows another currency by its code, never with a dollar sign', () => {
		expect(formatMoney(123456, 'EUR')).toBe('1,234.56 EUR');
		expect(formatMoney(-50, 'CAD')).toBe('-0.50 CAD');
		expect(formatMoney(100000, 'GBP')).toBe('1,000 GBP');
	});
});

describe('moneyUnit', () => {
	it('is a dollar sign for US dollars only', () => {
		expect([moneyUnit('USD'), moneyUnit('EUR')]).toEqual(['$', 'EUR']);
	});
});
