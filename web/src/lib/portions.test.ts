import { describe, expect, it } from 'vitest';
import {
	currentPortions,
	entrySplit,
	entrySplitErrors,
	entrySplitInput,
	portionErrors,
	portionsInput,
	portionsTotal,
	splitChanged,
	typeChoices,
	typePortions
} from './portions';

const members = [
	{ id: 1, name: 'Jordan' },
	{ id: 2, name: 'Casey' }
];
const type = (id: number, name: string, useCount: number, archived = false) => ({
	id,
	groupId: 5,
	name,
	useCount,
	archived,
	portions: [
		{ personId: 1, bp: 4250 },
		{ personId: 2, bp: 5750 }
	]
});
const household = type(10, 'Household', 3);

describe('typeChoices', () => {
	const types = [type(1, 'Pets', 1), household, type(3, 'Old', 9, true), type(4, 'Fun', 1)];

	it('offers the active types, most used first, then by name', () => {
		expect(typeChoices(types, null).map((t) => t.label)).toEqual(['Household', 'Fun', 'Pets']);
	});

	it('keeps the archived type it has now, and no other', () => {
		expect(typeChoices(types, 3).at(-1)).toEqual({ id: 3, label: 'Old (archived)' });
		expect(typeChoices(types, 1)).toHaveLength(3);
	});
});

describe('percentages', () => {
	it('shows one field for each member', () => {
		expect(typePortions(household, [...members, { id: 3 }])).toEqual([
			{ personId: 1, percent: '42.5' },
			{ personId: 2, percent: '57.5' },
			{ personId: 3, percent: '0' }
		]);
	});

	it('checks each one, then the total', () => {
		const of = (a: string, b: string) => [
			{ personId: 1, percent: a },
			{ personId: 2, percent: b }
		];
		expect(portionErrors(of('40', '60'))).toEqual({});
		expect(portionErrors(of('40', '50'))).toEqual({
			portions: 'The percentages must add up to 100%.'
		});
		expect(Object.keys(portionErrors(of('x', '60')))).toEqual(['portion-1']);
		expect(portionsTotal(of('x', '60'))).toBe(6000);
		expect(portionsInput(of('33.33', '66.67'))).toEqual([
			{ personId: 1, bp: 3333 },
			{ personId: 2, bp: 6667 }
		]);
	});

	it("tells its own percentages from the type's, in any order and without zeros", () => {
		const same = [...household.portions].reverse().concat({ personId: 3, bp: 0 });
		expect(splitChanged(same, household)).toBe(false);
		expect(splitChanged([{ personId: 1, bp: 10000 }], household)).toBe(true);
		expect(splitChanged(same, undefined)).toBe(false);
	});
});

describe('entrySplit', () => {
	const entry = { billTypeId: 10, payerId: 1, portions: household.portions };
	const was = entrySplit(entry, members, members);

	it('sends nothing that did not change', () => {
		expect(entrySplitInput(was, was)).toEqual({});
		expect(entrySplitErrors(was, was)).toEqual({});
	});

	it('sends another payer alone', () => {
		expect(entrySplitInput({ ...was, payerId: 2 }, was)).toEqual({ payerId: 2 });
	});

	it('sends another type with the percentages it shows', () => {
		const f = { ...was, billTypeId: 11 };
		expect(entrySplitInput(f, was)).toEqual({ billTypeId: 11, portions: household.portions });
	});

	it('checks percentages that changed', () => {
		const f = { ...was, portions: [{ personId: 1, percent: '10' }, was.portions[1]!] };
		expect(entrySplitErrors(f, was)).toEqual({ portions: 'The percentages must add up to 100%.' });
	});

	it('keeps someone who left until a new split drops them', () => {
		const left = entrySplit(entry, members.slice(0, 1), members);
		expect(left.portions).toEqual([
			{ personId: 1, percent: '42.5' },
			{ personId: 2, percent: '57.5', former: 'Casey' }
		]);
		expect(currentPortions(left.portions)).toEqual([{ personId: 1, percent: '42.5' }]);
	});

	it('is empty without a payment in a group', () => {
		expect(entrySplit(undefined, members, members).portions).toEqual([]);
	});
});
