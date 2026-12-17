import { describe, expect, it } from 'vitest';
import {
	comparisonChoices,
	comparisonText,
	differenceText,
	monthsText,
	monthYear,
	scheduleColumns,
	splitSegments,
	splitText,
	whatIfQuery
} from './loan';

const payment = (on: string, p: number, i: number, e: number, more = {}) => ({
	on,
	paidCents: p + i + e,
	principalCents: p,
	interestCents: i,
	escrowCents: e,
	extraCents: 0,
	estimated: false,
	future: false,
	...more
});

describe('splitSegments', () => {
	it('gives three labeled segments whose widths follow the cents and sum to 100', () => {
		const s = splitSegments({ principalCents: 30025, interestCents: 123904, escrowCents: 60071 });
		expect(s.map((x) => x.key)).toEqual(['principal', 'interest', 'escrow']);
		expect(s.map((x) => x.label)).toEqual([
			'Principal $300.25',
			'Interest $1,239.04',
			'Escrow $600.71'
		]);
		expect(s.reduce((sum, x) => sum + x.width, 0)).toBeCloseTo(100, 9);
		expect(s[0]!.width).toBeCloseTo(14.03, 2);
		expect(s[1]!.width).toBeCloseTo(57.9, 2);
		expect(s[2]!.width).toBeCloseTo(28.07, 2);
		// Each segment starts where the one before it ends.
		expect(s[0]!.x).toBe(0);
		expect(s[1]!.x).toBeCloseTo(s[0]!.width, 9);
		expect(s[2]!.x).toBeCloseTo(s[0]!.width + s[1]!.width, 9);
	});

	it('leaves escrow out when it is 0', () => {
		const s = splitSegments({ principalCents: 9000, interestCents: 1000, escrowCents: 0 });
		expect(s.map((x) => x.key)).toEqual(['principal', 'interest']);
		expect(s.map((x) => x.width)).toEqual([90, 10]);
	});

	it('is empty for a missed payment', () => {
		expect(splitSegments({ principalCents: 0, interestCents: 0, escrowCents: 0 })).toEqual([]);
	});
});

describe('splitText', () => {
	it('reads the split in one line for a screen reader', () => {
		expect(splitText({ principalCents: 30025, interestCents: 123904, escrowCents: 60071 })).toBe(
			'Principal $300.25, interest $1,239.04, escrow $600.71'
		);
		expect(splitText({ principalCents: 0, interestCents: 0, escrowCents: 0 })).toBe('No payment');
	});
});

describe('monthsText', () => {
	it('names years and months', () => {
		expect(monthsText(70)).toBe('5 years 10 months');
		expect(monthsText(13)).toBe('1 year 1 month');
		expect(monthsText(24)).toBe('2 years');
		expect(monthsText(3)).toBe('3 months');
		expect(monthsText(1)).toBe('1 month');
	});
});

describe('monthYear', () => {
	it('reads a date as its month and year', () => {
		expect(monthYear('2047-03-01')).toBe('Mar 2047');
	});
});

describe('comparisonText', () => {
	it('gives the interest saved, the new end and how much sooner', () => {
		expect(
			comparisonText(
				{ interestSavedCents: 6342015, baseMonths: 314, fastMonths: 244 },
				'2047-03-01'
			)
		).toBe('Saves $63,420.15 in interest. Paid off Mar 1, 2047, 5 years 10 months sooner.');
	});

	it('says when the extra does not end the loan sooner', () => {
		expect(
			comparisonText({ interestSavedCents: 1250, baseMonths: 12, fastMonths: 12 }, '2027-12-10')
		).toBe('Saves $12.50 in interest. Paid off Dec 10, 2027, the same month.');
	});
});

describe('differenceText', () => {
	it('names the side that leaves more in savings on the end date', () => {
		expect(differenceText({ saveSideCents: 56000, fastSideCents: 57400 }, '2052-12-01')).toBe(
			'Paying faster leaves $14.00 more in savings by Dec 1, 2052.'
		);
		expect(differenceText({ saveSideCents: 60000, fastSideCents: 57400 }, '2052-12-01')).toBe(
			'Saving leaves $26.00 more in savings by Dec 1, 2052.'
		);
		expect(differenceText({ saveSideCents: 100, fastSideCents: 100 }, '2052-12-01')).toBe(
			'Both leave the same in savings by Dec 1, 2052.'
		);
	});
});

describe('whatIfQuery', () => {
	it('is empty until an extra amount is typed', () => {
		expect(whatIfQuery('', '')).toEqual({ query: {} });
		expect(whatIfQuery('  ', '4.1')).toEqual({ query: {} });
	});

	it('sends the extra alone, then both', () => {
		expect(whatIfQuery('50', '')).toEqual({ query: { extraCents: 5000 } });
		expect(whatIfQuery('$1,000.5', '4.1')).toEqual({
			query: { extraCents: 100050, savingsRateBp: 410 }
		});
	});

	it('treats an extra of 0 as no what-if, never sent', () => {
		for (const zero of ['0', '$0', '0.00', '0.', '.0', ' 00 ']) {
			expect(whatIfQuery(zero, '4')).toEqual({ query: {} });
		}
	});

	it('names fields that do not parse', () => {
		expect(whatIfQuery('abc', '200')).toEqual({
			errors: {
				extra: 'Enter an amount like 12.50.',
				rate: 'Enter a percentage from 0 to 100, like 33.33.'
			}
		});
	});
});

describe('scheduleColumns', () => {
	const payments = [
		payment('2026-09-10', 8800, 1200, 5000, { estimated: true }),
		payment('2026-10-10', 8888, 1112, 5000),
		payment('2026-11-10', 0, 0, 0, { paidCents: 0 }),
		payment('2026-12-10', 9090, 910, 5000, { estimated: true, future: true }),
		payment('2027-01-10', 4000, 100, 5000, { estimated: true, future: true })
	];

	it('marks estimated and future columns and where today falls', () => {
		const s = scheduleColumns(payments);
		expect(s.columns.map((c) => c.estimated)).toEqual([true, false, false, true, true]);
		expect(s.columns.map((c) => c.future)).toEqual([false, false, false, true, true]);
		expect(s.todayIndex).toBe(3);
	});

	it('stacks principal at the bottom, then interest, then escrow, against the tallest column', () => {
		const s = scheduleColumns(payments, 100);
		const first = s.columns[0]!;
		// The tallest columns pay $150.00; each is the full height.
		expect(first.rects.map((r) => r.key)).toEqual(['principal', 'interest', 'escrow']);
		const [p, i, e] = [first.rects[0]!, first.rects[1]!, first.rects[2]!];
		expect(p.height).toBeCloseTo((8800 / 15000) * 100, 9);
		expect(p.y + p.height).toBeCloseTo(100, 9);
		expect(i.y + i.height).toBeCloseTo(p.y, 9);
		expect(e.y + e.height).toBeCloseTo(i.y, 9);
		expect(e.y).toBeCloseTo(0, 9);
		// A missed payment has no rects; the short last payment is shorter.
		expect(s.columns[2]!.rects).toEqual([]);
		const last = s.columns[4]!.rects;
		expect(last[2]!.y).toBeCloseTo(100 - (9100 / 15000) * 100, 9);
	});

	it('reads each column as its date and split, marking estimates', () => {
		const s = scheduleColumns(payments);
		expect(s.columns[0]!.text).toBe(
			'Sep 10, 2026 (estimate): principal $88.00, interest $12.00, escrow $50.00'
		);
		expect(s.columns[1]!.text).toBe(
			'Oct 10, 2026: principal $88.88, interest $11.12, escrow $50.00'
		);
		expect(s.columns[2]!.text).toBe('Nov 10, 2026: no payment');
	});

	it('puts today after the last column when nothing is in the future', () => {
		expect(scheduleColumns(payments.slice(0, 2)).todayIndex).toBe(2);
		expect(scheduleColumns([]).columns).toEqual([]);
	});
});

describe('comparisonChoices', () => {
	const savings = (accountId: number, name: string, rateBp: number) => ({
		accountId,
		name,
		balanceCents: 100000,
		rateBp
	});
	it('starts on the first choice with its rate', () => {
		const c = comparisonChoices([
			savings(3, 'High-Yield Savings', 410),
			savings(4, 'Rainy day', 385)
		]);
		expect(c.accountId).toBe(3);
		expect(c.rate).toBe('4.10');
		expect(c.options).toEqual([
			{ accountId: 3, label: 'High-Yield Savings, 4.10%', rate: '4.10' },
			{ accountId: 4, label: 'Rainy day, 3.85%', rate: '3.85' }
		]);
	});
	it('starts empty without a savings account', () => {
		expect(comparisonChoices([])).toEqual({ accountId: null, rate: '', options: [] });
	});
});
