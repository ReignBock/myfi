import { describe, expect, it } from 'vitest';
import { financeDayFor } from './financeday';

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
