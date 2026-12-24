import { describe, expect, it } from 'vitest';
import { currentTab, tabHref } from './tabs';

const ids = ['transactions', 'due'];
const at = (q: string) => new URL(`http://localhost/accounts/7${q}`);

describe('currentTab', () => {
	it('is the first tab without a tab in the address', () => {
		expect(currentTab(at(''), ids)).toBe('transactions');
	});
	it('is the tab the address names', () => {
		expect(currentTab(at('?tab=due'), ids)).toBe('due');
	});
	it('is the first tab for a tab the screen does not have', () => {
		expect(currentTab(at('?tab=schedule'), ids)).toBe('transactions');
		expect(currentTab(at('?tab='), ids)).toBe('transactions');
	});
});

describe('tabHref', () => {
	it('sets the tab and keeps other parameters', () => {
		expect(tabHref(at('?since=2026-01-01'), 'due', ids)).toBe(
			'/accounts/7?since=2026-01-01&tab=due'
		);
	});
	it('drops the tab for the first tab', () => {
		expect(tabHref(at('?tab=due'), 'transactions', ids)).toBe('/accounts/7');
	});
});
