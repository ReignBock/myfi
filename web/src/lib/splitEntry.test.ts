import { describe, expect, it } from 'vitest';
import {
	entryForm,
	entryProblem,
	entryQuery,
	splitLoss,
	toEntryInput,
	toTransactionSplit,
	validateEntry,
	validateTransactionSplit,
	type SplitEntryDetail
} from './splitEntry';

const today = '2026-12-26';
const members = [
	{ id: 1, name: 'Jordan' },
	{ id: 2, name: 'Casey' }
];
const portions = [
	{ personId: 1, bp: 4000 },
	{ personId: 2, bp: 6000 }
];
const detail = {
	entry: {
		entryId: 7,
		groupId: 5,
		billTypeId: 10,
		billTypeName: 'Household',
		name: 'Plumber',
		payerId: 1,
		date: '2026-12-10',
		month: '2026-12',
		actualCents: 12000,
		comment: 'Kitchen',
		overdue: false,
		portions
	},
	people: members
} as unknown as SplitEntryDetail;
const was = entryForm(detail, members, today);

describe('entryQuery', () => {
	it('names the group and payment, and the month when it is known', () => {
		expect(entryQuery(5, 7, '2026-12')).toBe('group=5&month=2026-12&entry=7');
		expect(entryQuery(5, 7)).toBe('group=5&entry=7');
	});
});

describe('the form of a payment', () => {
	it('sends nothing that did not change', () => {
		expect(validateEntry(was, was)).toEqual({});
		expect(toEntryInput(was, was)).toEqual({});
	});

	it('sends each change alone', () => {
		expect(toEntryInput({ ...was, name: ' Pipes ' }, was)).toEqual({ name: 'Pipes' });
		expect(toEntryInput({ ...was, amount: '99.5' }, was)).toEqual({ actualCents: 9950 });
		expect(toEntryInput({ ...was, date: '2026-12-11' }, was)).toEqual({ date: '2026-12-11' });
		expect(toEntryInput({ ...was, comment: '' }, was)).toEqual({ comment: '' });
		expect(toEntryInput({ ...was, payerId: 2 }, was)).toEqual({ payerId: 2 });
	});

	it('clears a typed amount', () => {
		const cleared = { ...was, amount: ' ' };
		expect(validateEntry(cleared, was)).toEqual({});
		expect(toEntryInput(cleared, was)).toEqual({ clearActual: true });
		// One that never had an amount sends nothing.
		const none = { ...was, amount: '' };
		expect(toEntryInput({ ...none, amount: ' ' }, none)).toEqual({});
	});

	it('checks what changed', () => {
		const bad = { ...was, name: ' ', amount: 'x', date: '', comment: 'x'.repeat(501) };
		expect(Object.keys(validateEntry(bad, was)).sort()).toEqual([
			'amount',
			'comment',
			'date',
			'name'
		]);
	});

	it('puts a refusal on its field, and any other at the top', () => {
		expect(entryProblem({ title: 'x', field: 'actualCents', detail: 'No.' })).toEqual({
			amount: 'No.'
		});
		expect(entryProblem({ title: 'x', field: 'payerId', detail: 'No.' })).toEqual({
			payerId: 'No.'
		});
	});
});

describe('splitting a transaction', () => {
	const split = {
		groupId: 5,
		billTypeId: 10,
		payerId: 1,
		own: false,
		portions: [
			{ personId: 1, percent: '50' },
			{ personId: 2, percent: '50' }
		]
	} as Parameters<typeof toTransactionSplit>[2];

	it('needs a name of at most 80 characters', () => {
		expect(validateTransactionSplit('Plumber', '')).toEqual({});
		expect(validateTransactionSplit(' ', '')).toHaveProperty('name');
		expect(validateTransactionSplit('x'.repeat(81), '')).toHaveProperty('name');
	});

	it('sends percentages only when they are its own', () => {
		const body = { groupId: 5, billTypeId: 10, payerId: 1, name: 'Plumber' };
		expect(toTransactionSplit(' Plumber ', ' ', split)).toEqual(body);
		expect(toTransactionSplit('Plumber', 'Kitchen', { ...split, own: true })).toEqual({
			...body,
			comment: 'Kitchen',
			portions: [
				{ personId: 1, bp: 5000 },
				{ personId: 2, bp: 5000 }
			]
		});
	});
});

describe('splitLoss', () => {
	const type = { id: 10, groupId: 5, name: 'Household', archived: false, useCount: 1, portions };
	const plain = { name: 'PLUMBER CO', comment: '', portions };

	it('is nothing for a split that says no more than the bank and the type', () => {
		expect(splitLoss(plain, ' PLUMBER CO ', type)).toBeNull();
	});

	it('names what a person typed', () => {
		expect(splitLoss({ ...plain, comment: 'Kitchen' }, 'PLUMBER CO', type)).toBe('its comment');
		const all = { name: 'Pipes', comment: 'Kitchen', portions: [{ personId: 1, bp: 10000 }] };
		expect(splitLoss(all, 'PLUMBER CO', type)).toBe(
			'its name, its comment and its own percentages'
		);
	});
});
