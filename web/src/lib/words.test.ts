import { expect, it } from 'vitest';
import { joinNames } from './words';

it('joins names for a sentence', () => {
	expect(joinNames([])).toBe('');
	expect(joinNames(['A'])).toBe('A');
	expect(joinNames(['A', 'B'])).toBe('A and B');
	expect(joinNames(['A', 'B', 'C'])).toBe('A, B and C');
});
