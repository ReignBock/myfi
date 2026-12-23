import { describe, expect, it } from 'vitest';
import type { components } from './api/schema';
import {
	centsToInput,
	dateWindow,
	defaults,
	problemErrors,
	toInput,
	validate,
	type FormState
} from './billForm';
import type { Me } from './session';

type BillType = components['schemas']['BillType'];
type Group = components['schemas']['Group'];

const me: Me = {
	kind: 'person',
	person: { id: 1, name: 'Jordan' },
	timeZone: 'America/Chicago',
	today: '2026-11-15',
	dates: { dateFormat: 'mdy-short', clock: '12h' }
};

const group: Group = {
	id: 7,
	name: 'House',
	currentMonth: '2026-11',
	members: [
		{ id: 1, name: 'Jordan' },
		{ id: 2, name: 'Casey' }
	]
};

function type(id: number, name: string, useCount: number, archived = false, bp = 5000): BillType {
	return {
		id,
		groupId: 7,
		name,
		useCount,
		archived,
		portions: [
			{ personId: 1, bp },
			{ personId: 2, bp: 10000 - bp }
		]
	};
}

const types = [
	type(1, 'Repairs', 2),
	type(2, 'Old rent', 40, true),
	type(3, 'Groceries', 10, false, 6000),
	type(4, 'Electric', 9)
];

function filled(over: Partial<FormState> = {}): FormState {
	return { ...defaults(me, group, types), amount: '42.50', payee: 'Corner Market', ...over };
}

describe('defaults', () => {
	it('picks the most used active type', () => {
		expect(defaults(me, group, types).billTypeId).toBe(3);
	});
	it('skips archived types', () => {
		expect(defaults(me, group, [type(2, 'Old rent', 40, true)]).billTypeId).toBeNull();
	});
	it('uses today in the install time zone, me as payer, and the type percentages', () => {
		const s = defaults(me, group, types);
		expect(s.date).toBe('2026-11-15');
		expect(s.today).toBe('2026-11-15');
		expect(s.payerId).toBe(1);
		expect(s.amount).toBe('');
		expect(s.payee).toBe('');
		expect(s.overrideSplit).toBe(false);
		expect(s.portions).toEqual([
			{ personId: 1, percent: '60' },
			{ personId: 2, percent: '40' }
		]);
	});
	it('falls back to the first member when me is not one', () => {
		const other = { ...me, person: { id: 9, name: 'Riley' } };
		expect(defaults(other, group, types).payerId).toBe(1);
	});
});

describe('validate', () => {
	it('accepts a filled form', () => {
		expect(validate(filled())).toEqual({});
	});
	it.each(['', 'abc', '0', '12.345', '-5'])('rejects the amount %j', (amount) => {
		expect(validate(filled({ amount })).amount).toBeTruthy();
	});
	it('uses the parseDollars message', () => {
		expect(validate(filled({ amount: 'abc' })).amount).toBe('Enter an amount like 12.50.');
	});
	it('allows a blank amount when the amount is optional', () => {
		expect(validate(filled({ amount: '', amountOptional: true }))).toEqual({});
	});
	it('requires a payee', () => {
		expect(validate(filled({ payee: '   ' })).payee).toBe('Enter who was paid.');
		expect(validate(filled({ payee: 'x'.repeat(81) })).payee).toBe(
			'The payee must be at most 80 characters.'
		);
	});
	it('requires a date inside the allowed range', () => {
		expect(validate(filled({ date: '' })).date).toBe('Enter the date.');
		expect(validate(filled({ date: '2024-11-14' })).date).toBe(
			'The date must be from 2024-11-15 to 2027-11-15.'
		);
		expect(validate(filled({ date: '2027-11-16' })).date).toBeTruthy();
		expect(validate(filled({ date: '2024-11-15' })).date).toBeUndefined();
		expect(validate(filled({ date: '2027-11-15' })).date).toBeUndefined();
	});
	it('lets an edit keep an old date', () => {
		expect(
			validate(filled({ date: '2020-01-01', originalDate: '2020-01-01' })).date
		).toBeUndefined();
	});
	it('rejects portions not totaling 100%', () => {
		const s = filled({
			overrideSplit: true,
			portions: [
				{ personId: 1, percent: '50' },
				{ personId: 2, percent: '40' }
			]
		});
		expect(validate(s).portions).toBe('The percentages must add up to 100%.');
	});
	it('rejects a percentage it cannot read', () => {
		const s = filled({
			overrideSplit: true,
			portions: [
				{ personId: 1, percent: 'half' },
				{ personId: 2, percent: '50' }
			]
		});
		expect(validate(s)['portion-1']).toBe('Enter a percentage from 0 to 100, like 33.33.');
	});
	it('ignores the portions when the split is not changed', () => {
		const s = filled({ portions: [{ personId: 1, percent: '1' }] });
		expect(validate(s)).toEqual({});
	});
});

describe('dateWindow', () => {
	it('runs 24 months back and 12 ahead, as the server counts them', () => {
		expect(dateWindow('2026-11-15')).toEqual({ first: '2024-11-15', last: '2027-11-15' });
		expect(dateWindow('2028-02-29')).toEqual({ first: '2026-03-01', last: '2029-03-01' });
	});
});

describe('toInput', () => {
	it('sends cents and leaves portions out by default', () => {
		expect(toInput(filled({ payee: '  Corner Market ', comment: ' ok ' }), types)).toEqual({
			billTypeId: 3,
			payee: 'Corner Market',
			payerId: 1,
			date: '2026-11-15',
			actualCents: 4250,
			comment: 'ok'
		});
	});
	it('sends the changed split in basis points', () => {
		const body = toInput(
			filled({
				overrideSplit: true,
				portions: [
					{ personId: 1, percent: '33.33' },
					{ personId: 2, percent: '66.67' }
				]
			}),
			types
		);
		expect(body.portions).toEqual([
			{ personId: 1, bp: 3333 },
			{ personId: 2, bp: 6667 }
		]);
	});
	it('leaves out a blank optional amount', () => {
		expect(
			toInput(filled({ amount: '', amountOptional: true }), types).actualCents
		).toBeUndefined();
	});
	it('restores the type split on an edit that turned the change off', () => {
		const s = filled({
			billTypeId: 4,
			originalTypeId: 4,
			ownPortions: [
				{ personId: 1, bp: 2500 },
				{ personId: 2, bp: 7500 }
			]
		});
		expect(toInput(s, types).portions).toEqual([
			{ personId: 1, bp: 5000 },
			{ personId: 2, bp: 5000 }
		]);
		const same = { ...s, ownPortions: types[3]!.portions };
		expect(toInput(same, types).portions).toBeUndefined();
	});
});

describe('centsToInput', () => {
	it('writes cents as the field shows them', () => {
		expect(centsToInput(21250)).toBe('212.50');
		expect(centsToInput(21200)).toBe('212.00');
		expect(centsToInput(0)).toBe('0.00');
		expect(centsToInput(5)).toBe('0.05');
	});
});

describe('problemErrors', () => {
	it('puts a server message on its field', () => {
		expect(problemErrors({ title: 'x', field: 'actualCents', detail: 'Too big.' })).toEqual({
			amount: 'Too big.'
		});
		expect(problemErrors({ title: 'x', field: 'date', detail: 'Bad date.' })).toEqual({
			date: 'Bad date.'
		});
	});
	it('puts an unknown field at the top', () => {
		expect(problemErrors({ title: 'x', field: 'month', detail: 'No.' })).toEqual({ top: 'No.' });
	});
});

describe('a bill whose split names a former member', () => {
	// Riley (3) left the group after this bill was entered with 50/25/25.
	const own = [
		{ personId: 1, bp: 5000 },
		{ personId: 2, bp: 2500 },
		{ personId: 3, bp: 2500 }
	];
	function edit(over: Partial<FormState> = {}): FormState {
		return filled({
			billTypeId: 4,
			originalTypeId: 4,
			ownPortions: own,
			overrideSplit: true,
			portions: [
				{ personId: 1, percent: '50' },
				{ personId: 2, percent: '25' },
				{ personId: 3, percent: '25', former: 'Riley' }
			],
			...over
		});
	}

	it('validates the kept split at 100%', () => {
		expect(validate(edit())).toEqual({});
	});
	it('sends no portions, so the server keeps the split', () => {
		expect(toInput(edit(), types).portions).toBeUndefined();
	});
	it('rejects a changed split that still gives the former member a share', () => {
		const s = edit({
			portions: [
				{ personId: 1, percent: '40' },
				{ personId: 2, percent: '35' },
				{ personId: 3, percent: '25', former: 'Riley' }
			]
		});
		expect(validate(s).portions).toMatch(/has left the group/);
	});
	it('sends the type split for current members when the change is turned off', () => {
		const s = edit({
			overrideSplit: false,
			portions: [
				{ personId: 1, percent: '50' },
				{ personId: 2, percent: '50' }
			]
		});
		expect(validate(s)).toEqual({});
		expect(toInput(s, types).portions).toEqual([
			{ personId: 1, bp: 5000 },
			{ personId: 2, bp: 5000 }
		]);
	});
	it('sends portions when the type changes, even with the same percentages', () => {
		expect(toInput(edit({ billTypeId: 1 }), types).portions).toBeDefined();
	});
});

describe('an edit that keeps a changed split', () => {
	it('sends no portions when the percentages are unchanged', () => {
		const s = filled({
			billTypeId: 4,
			originalTypeId: 4,
			ownPortions: [
				{ personId: 1, bp: 2500 },
				{ personId: 2, bp: 7500 }
			],
			overrideSplit: true,
			portions: [
				{ personId: 1, percent: '25' },
				{ personId: 2, percent: '75' }
			]
		});
		expect(toInput(s, types).portions).toBeUndefined();
	});
});
