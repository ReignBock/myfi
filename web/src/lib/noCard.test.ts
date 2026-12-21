import { describe, expect, it } from 'vitest';

// The page system has no Card: screens are a surface with sections, tables
// and popups. No file may bring Card back.
const files = import.meta.glob('/src/**/*.{svelte,ts}', {
	query: '?raw',
	import: 'default',
	eager: true
}) as Record<string, string>;

describe('the page system', () => {
	it('has no Card left', () => {
		const left = Object.entries(files)
			.filter(
				([path, text]) => !path.endsWith('noCard.test.ts') && /[/']Card\.svelte|<Card\b/.test(text)
			)
			.map(([path]) => path);
		expect(left).toEqual([]);
	});

	it('reads every screen', () => {
		expect(Object.keys(files).length).toBeGreaterThan(100);
	});
});
