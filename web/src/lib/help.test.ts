import { describe, expect, it } from 'vitest';
import {
	addHelp,
	afterAllocationHelp,
	afterFinanceDayHelp,
	allocatedHelp,
	lowestPointHelp,
	syncNowHelp
} from './help.ts';
import type { HelpPart } from './account.ts';

const text = (parts: HelpPart[]) => parts.map((p) => p.text).join('');

describe('help tips', () => {
	it('shows the two amounts Balance after allocation comes from', () => {
		const h = afterAllocationHelp(668479, 500000);
		expect(text(h)).toContain('$6,684.79 less $1,684.79.');
		expect(h.filter((p) => p.value)).toHaveLength(2);
	});
	it('says that a Savings deposit comes off until it arrives', () => {
		for (const help of [afterAllocationHelp(668479, 500000), afterFinanceDayHelp])
			expect(text(help)).toContain('A Savings deposit comes off until it arrives in savings');
	});
	it('says which payments count, by finance day or by date', () => {
		expect(text(allocatedHelp(true))).toContain('for this finance day');
		expect(text(allocatedHelp(true))).toContain('your Savings deposits');
		expect(text(allocatedHelp(false))).toContain('next due date');
	});
	it('gives the syncs left only when known', () => {
		expect(text(syncNowHelp(0))).toMatch(/Left now: 0$/);
		expect(text(syncNowHelp())).not.toContain('Left now');
	});
	it('says what + adds, by whether the bank sends transactions', () => {
		expect(text(addHelp(true))).toContain('Adds a transaction to this account');
		expect(text(addHelp(false))).toContain('Adds a bill paid from this account');
	});
	it('explains a lowest point below zero only when it is', () => {
		expect(text(lowestPointHelp(-1))).toContain('Below zero');
		expect(text(lowestPointHelp(0))).not.toContain('Below zero');
	});
});
