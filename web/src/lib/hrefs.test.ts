import { describe, expect, it } from 'vitest';
import { accountHref, billHref, entryHref } from './hrefs';

describe('billHref', () => {
	it('names the bill, and the due date and payment when they are given', () => {
		expect(billHref(7)).toBe('/bills/7');
		expect(billHref(7, '2026-12-20')).toBe('/bills/7?due=2026-12-20');
		expect(billHref(7, '2026-12-20', 2)).toBe('/bills/7?due=2026-12-20&payment=2');
	});
});

describe('accountHref', () => {
	it('takes a query', () => {
		expect(accountHref(3)).toBe('/accounts/3');
		expect(accountHref(3, '?since=2026-12-04')).toBe('/accounts/3?since=2026-12-04');
	});
});

describe('entryHref', () => {
	it('names the group and payment, and the month when it is known', () => {
		expect(entryHref(5, 7, '2026-12')).toBe('/splits?group=5&month=2026-12&entry=7');
		expect(entryHref(5, 7)).toBe('/splits?group=5&entry=7');
	});
});
