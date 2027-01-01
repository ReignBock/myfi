import { describe, expect, it } from 'vitest';
import { withLine } from './notice.svelte.ts';

describe('withLine', () => {
	it('keeps one line for a bill, the last, and one for each other text', () => {
		const lines = [
			{ key: 'bill:1', text: 'Phone is deleted.' },
			{ key: 'a', text: 'a' },
			{ key: 'bill:1', text: 'Phone: No.' },
			{ key: 'b', text: 'b' },
			{ key: 'a', text: 'a' }
		].reduce(withLine, []);
		expect(lines.map((l) => l.text)).toEqual(['Phone: No.', 'b', 'a']);
	});
});
