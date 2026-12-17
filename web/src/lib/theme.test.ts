import { beforeEach, describe, expect, it } from 'vitest';
import {
	loadThemeChoice,
	nextTheme,
	resolveTheme,
	saveThemeChoice,
	themeButtonLabel,
	themeName
} from './theme';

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

describe('the sidebar button', () => {
	it('cycles Auto, Light, Dark, then Auto again', () => {
		expect(nextTheme('system')).toBe('light');
		expect(nextTheme('light')).toBe('dark');
		expect(nextTheme('dark')).toBe('system');
	});
	it('names the current mode and the next one', () => {
		expect(themeButtonLabel('system')).toBe('Theme: Auto. Switch to Light.');
		expect(themeButtonLabel('light')).toBe('Theme: Light. Switch to Dark.');
		expect(themeButtonLabel('dark')).toBe('Theme: Dark. Switch to Auto.');
	});
	it('calls each choice by one name', () => {
		expect(['system', 'light', 'dark'].map((c) => themeName(c as 'system'))).toEqual([
			'Auto',
			'Light',
			'Dark'
		]);
	});
});
