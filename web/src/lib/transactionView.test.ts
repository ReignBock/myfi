import { afterEach, describe, expect, it, vi } from 'vitest';
import { financeDayPeriod, loadView, monthPeriod, parseCount, saveView } from './transactionView';

describe('monthPeriod', () => {
	it('is the current month unless one is picked', () => {
		expect(monthPeriod(null, '2026-12-23')).toEqual({
			key: '2026-12',
			since: '2026-12-01',
			until: '2026-12-31',
			earlier: '2026-11',
			later: '2027-01',
			current: true
		});
		expect(monthPeriod('2028-02', '2026-12-23')).toMatchObject({
			until: '2028-02-29',
			earlier: '2028-01',
			current: false
		});
	});
});

describe('financeDayPeriod', () => {
	it('runs from the finance day to the day before the next', () => {
		expect(financeDayPeriod(null, '2026-12-23', [1, 15])).toEqual({
			key: '2026-12-15',
			since: '2026-12-15',
			until: '2026-12-31',
			earlier: '2026-12-01',
			later: '2027-01-01',
			current: true
		});
	});
	it('starts today on a finance day', () => {
		expect(financeDayPeriod(null, '2026-12-15', [1, 15])?.key).toBe('2026-12-15');
	});
	it('keeps days 29 to 31 on the last day of a shorter month', () => {
		expect(financeDayPeriod('2027-01-31', '2026-12-23', [31])).toMatchObject({
			until: '2027-02-27',
			earlier: '2026-12-31',
			later: '2027-02-28',
			current: false
		});
	});
	it('steps back to where it came from', () => {
		const later = financeDayPeriod('2027-02-28', '2026-12-23', [31])!.later;
		expect(later).toBe('2027-03-31');
		expect(financeDayPeriod(later, '2026-12-23', [31])!.earlier).toBe('2027-02-28');
	});
	it('is null without finance days', () => {
		expect(financeDayPeriod(null, '2026-12-23', [])).toBeNull();
	});
});

describe('parseCount', () => {
	it('takes whole numbers from 1 to 100', () => {
		expect(['1', ' 20 ', '100'].map(parseCount)).toEqual([1, 20, 100]);
		expect(['', '0', '101', '-5', '2.5', 'ten'].map(parseCount)).toEqual(Array(6).fill(null));
	});
});

describe('the stored view', () => {
	afterEach(() => vi.unstubAllGlobals());
	function store(value: string | null) {
		const s = { value };
		vi.stubGlobal('localStorage', {
			getItem: () => s.value,
			setItem: (_: string, v: string) => (s.value = v)
		});
	}
	it('is Count and 20 at first, or when what is stored is not a view', () => {
		for (const v of [null, 'null', '{', '{"by":"year","count":0}']) {
			store(v);
			expect(loadView()).toEqual({ by: 'count', count: 20 });
		}
	});
	it('comes back as saved', () => {
		store(null);
		saveView({ by: 'financeDay', count: 50 });
		expect(loadView()).toEqual({ by: 'financeDay', count: 50 });
	});
});
