import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { contrast, themes, tint } from './tokens';

describe('contrast', () => {
	it('is 21 for black on white and 1 for equal colors', () => {
		expect(contrast('#000000', '#ffffff')).toBeCloseTo(21, 5);
		expect(contrast('#336699', '#336699')).toBeCloseTo(1, 5);
	});
});

describe.each(['dark', 'light'] as const)('%s theme', (name) => {
	const t = themes[name];
	for (const on of ['bg', 'surface', 'surface2', 'sidebar'] as const) {
		for (const fg of ['text', 'muted', 'accent', 'attention'] as const) {
			it(`${fg} on ${on} meets 4.5`, () => {
				expect(contrast(t[fg], t[on])).toBeGreaterThanOrEqual(4.5);
			});
		}
	}
	// A tag is its colour on a bubble of 16% of that colour over the surface.
	for (const fg of [
		'tagKind',
		'tagBank',
		'tagSynced',
		'tagManual',
		'tagShared',
		'tagCurrency',
		'tagHidden',
		'tagEstimate',
		'needs'
	] as const) {
		it(`${fg} tag on its bubble meets 4.5`, () => {
			expect(contrast(t[fg], tint(t[fg], t.surface, 0.16))).toBeGreaterThanOrEqual(4.5);
		});
	}
	it('onAccent on accent meets 4.5', () => {
		expect(contrast(t.onAccent, t.accent)).toBeGreaterThanOrEqual(4.5);
	});
	// The red "!" on a row that needs the person: a filled circle, an icon
	// that meets 3 on the surface, with its mark meeting 4.5 on the red.
	it('needs meets 3 on surface and surface2, onNeeds 4.5 on needs', () => {
		expect(contrast(t.needs, t.surface)).toBeGreaterThanOrEqual(3);
		expect(contrast(t.needs, t.surface2)).toBeGreaterThanOrEqual(3);
		expect(contrast(t.onNeeds, t.needs)).toBeGreaterThanOrEqual(4.5);
	});
	// The yellow triangle of a warning: its outline carries the shape.
	it('warningEdge meets 3 on surface and surface2, onWarning 4.5 on warning', () => {
		expect(contrast(t.warningEdge, t.surface)).toBeGreaterThanOrEqual(3);
		expect(contrast(t.warningEdge, t.surface2)).toBeGreaterThanOrEqual(3);
		expect(contrast(t.onWarning, t.warning)).toBeGreaterThanOrEqual(4.5);
	});
});

// The page system design (2026-12-20), section 5.2.
describe('page system values', () => {
	it.each([
		[
			'dark',
			{
				bg: '#0a0d14',
				sidebar: '#0d111a',
				surface: '#141a26',
				surface2: '#1b2231',
				border: '#263043',
				text: '#e8ecf3',
				muted: '#8b96ab',
				accent: '#5b9cf5',
				onAccent: '#0a0d14',
				attention: '#f0a33a'
			}
		],
		[
			'light',
			{
				bg: '#e9edf2',
				sidebar: '#f4f6f9',
				surface: '#ffffff',
				surface2: '#f1f4f8',
				border: '#e1e6ed',
				text: '#111827',
				muted: '#5b6576',
				accent: '#1d63d8',
				onAccent: '#ffffff',
				attention: '#a74c08'
			}
		]
	] as const)('%s matches the design', (name, want) => {
		expect(themes[name]).toMatchObject(want);
	});
});

describe('app.css', () => {
	const css = readFileSync(new URL('../app.css', import.meta.url), 'utf8');
	it('declares every light token in the fallback for a device that prefers light', () => {
		const fallback = css.slice(css.indexOf('@media (prefers-color-scheme: light)'));
		for (const [key, value] of Object.entries(themes.light)) {
			const prop = '--' + key.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());
			expect(fallback, `fallback ${prop}`).toContain(`${prop}: ${value};`);
		}
	});
	it.each(['dark', 'light'] as const)('declares every %s token', (name) => {
		for (const [key, value] of Object.entries(themes[name])) {
			const prop = '--' + key.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());
			expect(css, `${name} ${prop}`).toContain(`${prop}: ${value};`);
		}
	});
});
