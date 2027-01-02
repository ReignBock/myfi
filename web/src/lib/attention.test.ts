import { describe, expect, it } from 'vitest';
import {
	attentionAction,
	attentionWords,
	byLevel,
	predictionsText,
	warningsText
} from './attention';

const base = {
	accountId: 4,
	accountName: 'Card',
	code: '',
	message: '',
	at: '2026-12-20T00:00:00Z'
};
const alert = { ...base, level: 'alert' as const };
const warning = { ...base, level: 'warning' as const };

describe('byLevel', () => {
	it('splits the alerts from the warnings, each in order', () => {
		const items = [
			{ id: 1, level: 'warning' },
			{ id: 2, level: 'alert' },
			{ id: 3, level: 'warning' }
		];
		expect(byLevel(items)).toEqual({ alerts: [items[1]], warnings: [items[0], items[2]] });
	});
});

describe('attentionWords', () => {
	it('says what is overdue and what is left to pay', () => {
		const due = { ...alert, kind: 'due' as const, on: '2026-12-20', amountCents: 2500 };
		expect(attentionWords({ ...due, payoff: false })).toEqual({
			text: 'The Dec 20, 2026 payment is overdue',
			facts: ['$25 left to pay']
		});
		expect(attentionWords({ ...due, level: 'warning', payoff: true, name: 'Sofa' })).toEqual({
			text: 'The Dec 20, 2026 payoff date has passed',
			facts: ['Sofa', '$25 left to pay']
		});
	});
	it('gives both amounts of a charge that differs', () => {
		expect(
			attentionWords({
				...warning,
				kind: 'difference',
				name: 'Water',
				on: '2026-12-12',
				amountCents: 5000,
				expectedCents: 4500
			})
		).toEqual({ text: 'Water was $50, not $45 as expected', facts: ['Dec 12, 2026'] });
	});
	it('says the amounts of a bill in its currency', () => {
		const euros = { on: '2026-12-12', amountCents: 6500, currency: 'EUR' };
		expect(attentionWords({ ...alert, ...euros, kind: 'bill', name: 'Flat' }).facts).toEqual([
			'Due Dec 12, 2026',
			'65 EUR left to pay'
		]);
		expect(
			attentionWords({
				...warning,
				...euros,
				kind: 'difference',
				name: 'Water',
				expectedCents: 4500
			}).text
		).toBe('Water was 65 EUR, not 45 EUR as expected');
	});
	it('names pay that has not arrived, and a transaction that may be a link', () => {
		const at = { on: '2026-12-21', amountCents: 40000 };
		expect(attentionWords({ ...warning, ...at, kind: 'latePay', name: 'Side work' })).toEqual({
			text: 'Side work of Dec 21, 2026 has not arrived',
			facts: ['$400']
		});
		expect(
			attentionWords({
				...warning,
				...at,
				kind: 'link',
				name: 'NORTHWIND FIBER',
				message: 'This may pay a split bill.'
			})
		).toEqual({
			text: 'This may pay a split bill.',
			facts: ['NORTHWIND FIBER', 'Dec 21, 2026', '$400']
		});
	});
	it('names an overdue bill', () => {
		expect(
			attentionWords({
				...alert,
				kind: 'bill',
				name: 'City Utilities',
				on: '2026-12-20',
				amountCents: 13840
			})
		).toEqual({
			text: 'City Utilities is overdue',
			facts: ['Due Dec 20, 2026', '$138.40 left to pay']
		});
	});
	it('names the deposit to set for a savings account', () => {
		const about = { ...warning, accountName: 'Rainy Day Savings', expectedCents: 20000 };
		expect(
			attentionWords({ ...about, kind: 'depositRaise', amountCents: 23500, count: 2 })
		).toEqual({ text: 'Raise the Rainy Day Savings deposit to $235.00 to cover 2 promotions.' });
		expect(
			attentionWords({ ...about, kind: 'depositCorrect', amountCents: 15000, count: 0 })
		).toEqual({
			text: 'Your deposits to Rainy Day Savings look like $150.00 each finance day, not $200.00.'
		});
	});
	it('keeps the message of a bank error', () => {
		expect(attentionWords({ ...alert, kind: 'error', message: 'Sign in again.' })).toEqual({
			text: 'Sign in again.'
		});
	});
});

describe('the button and the counts', () => {
	it('names what the person does', () => {
		expect(attentionAction({ kind: 'kind' })).toBe('Check');
		expect(attentionAction({ kind: 'details' })).toBe('Add details');
		expect(attentionAction({ kind: 'due' })).toBe('Review');
		expect(attentionAction({ kind: 'bill' })).toBe('Review');
		expect(attentionAction({ kind: 'depositRaise' })).toBe('Accept');
		expect(attentionAction({ kind: 'depositCorrect' })).toBe('Accept');
		expect(attentionAction({ kind: 'error' })).toBe('Open');
	});
	it('counts in words', () => {
		expect([0, 1, 6].map(warningsText)).toEqual(['No warnings', '1 warning', '6 warnings']);
		expect(predictionsText(1)).toBe('1 predicted balance to confirm');
		expect(predictionsText(3)).toBe('3 predicted balances to confirm');
	});
});
