import { beforeEach, describe, expect, it } from 'vitest';
import { loadThemeChoice, resolveTheme, saveThemeChoice } from './theme';

describe('resolveTheme', () => {
	it('follows the device, dark unless it prefers light', () => {
		expect(resolveTheme('system', false)).toBe('dark');
		expect(resolveTheme('system', true)).toBe('light');
	});
	it('lets an explicit choice win', () => {
		expect(resolveTheme('dark', true)).toBe('dark');
		expect(resolveTheme('light', false)).toBe('light');
	});
});

describe('stored choice', () => {
	const store = new Map<string, string>();
	beforeEach(() => {
		store.clear();
		globalThis.localStorage = {
			getItem: (k: string) => store.get(k) ?? null,
			setItem: (k: string, v: string) => void store.set(k, v)
		} as Storage;
	});
	it('defaults to system', () => {
		expect(loadThemeChoice()).toBe('system');
	});
	it('round-trips under myfi.theme', () => {
		saveThemeChoice('light');
		expect(store.get('myfi.theme')).toBe('light');
		expect(loadThemeChoice()).toBe('light');
	});
	it('ignores an unknown stored value', () => {
		store.set('myfi.theme', 'purple');
		expect(loadThemeChoice()).toBe('system');
	});
});
