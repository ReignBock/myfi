import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { contrast, themes } from './tokens';

describe('contrast', () => {
	it('is 21 for black on white and 1 for equal colors', () => {
		expect(contrast('#000000', '#ffffff')).toBeCloseTo(21, 5);
		expect(contrast('#336699', '#336699')).toBeCloseTo(1, 5);
	});
});

describe.each(['dark', 'light'] as const)('%s theme', (name) => {
	const t = themes[name];
	for (const on of ['bg', 'surface'] as const) {
		for (const fg of ['text', 'muted', 'accent', 'attention'] as const) {
			it(`${fg} on ${on} meets 4.5`, () => {
				expect(contrast(t[fg], t[on])).toBeGreaterThanOrEqual(4.5);
			});
		}
	}
	it('onAccent on accent meets 4.5', () => {
		expect(contrast(t.onAccent, t.accent)).toBeGreaterThanOrEqual(4.5);
	});
});

describe('app.css', () => {
	const css = readFileSync(new URL('../app.css', import.meta.url), 'utf8');
	it.each(['dark', 'light'] as const)('declares every %s token', (name) => {
		for (const [key, value] of Object.entries(themes[name])) {
			const prop = '--' + key.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());
			expect(css, `${name} ${prop}`).toContain(`${prop}: ${value};`);
		}
	});
});
