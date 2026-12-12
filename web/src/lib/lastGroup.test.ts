import { afterEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { lastGroup, loadLastGroup, saveLastGroup } from './lastGroup';

function stubStorage() {
	const store = new Map<string, string>();
	vi.stubGlobal('sessionStorage', {
		getItem: (k: string) => store.get(k) ?? null,
		setItem: (k: string, v: string) => store.set(k, v)
	});
	return store;
}

afterEach(() => vi.unstubAllGlobals());

describe('lastGroup', () => {
	it('keeps the group id under myfi.lastGroup', () => {
		const store = stubStorage();
		expect(loadLastGroup()).toBeNull();
		saveLastGroup(12);
		expect(store.get('myfi.lastGroup')).toBe('12');
		expect(loadLastGroup()).toBe(12);
		expect(get(lastGroup)).toBe(12);
	});
	it('ignores a value that is not an id', () => {
		stubStorage().set('myfi.lastGroup', 'house');
		expect(loadLastGroup()).toBeNull();
	});
	it('works without storage', () => {
		vi.stubGlobal('sessionStorage', undefined);
		expect(loadLastGroup()).toBeNull();
		expect(() => saveLastGroup(3)).not.toThrow();
	});
});
