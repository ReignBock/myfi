import { describe, expect, it } from 'vitest';
import {
	billTypeForm,
	evenPortions,
	fieldErrors,
	nameError,
	toBillTypeInput,
	validateBillType
} from './groupSettings';

const two = [{ id: 1 }, { id: 2 }];
const three = [{ id: 1 }, { id: 2 }, { id: 3 }];

describe('nameError', () => {
	it('accepts a name', () => expect(nameError('  House ')).toBeNull());
	it('needs a name', () => expect(nameError('   ')).toBe('Enter a name.'));
	it('takes 60 characters, not 61', () => {
		expect(nameError('a'.repeat(60))).toBeNull();
		expect(nameError('a'.repeat(61))).toBe('The name must be at most 60 characters.');
	});
});

describe('evenPortions', () => {
	it('splits two people 50/50', () => {
		expect(evenPortions(two).map((p) => p.percent)).toEqual(['50', '50']);
	});
	it('gives the odd basis point to the first person', () => {
		expect(evenPortions(three).map((p) => p.percent)).toEqual(['33.34', '33.33', '33.33']);
	});
	it('gives one person 100%', () => {
		expect(evenPortions([{ id: 4 }])).toEqual([{ personId: 4, percent: '100' }]);
	});
	it('is empty with no members', () => expect(evenPortions([])).toEqual([]));
});

describe('billTypeForm', () => {
	it('starts a new type with an even split', () => {
		expect(billTypeForm(null, two)).toEqual({
			name: '',
			portions: [
				{ personId: 1, percent: '50' },
				{ personId: 2, percent: '50' }
			]
		});
	});
	it('fills an edit from the type, 0 for a member it does not name', () => {
		const type = {
			id: 9,
			groupId: 7,
			name: 'Mortgage',
			archived: false,
			useCount: 0,
			portions: [
				{ personId: 1, bp: 6667 },
				{ personId: 2, bp: 3333 }
			]
		};
		expect(billTypeForm(type, three).portions.map((p) => p.percent)).toEqual([
			'66.67',
			'33.33',
			'0'
		]);
	});
});

describe('validateBillType', () => {
	it('accepts a name and a 100% split', () => {
		expect(validateBillType({ ...billTypeForm(null, three), name: 'Repairs' })).toEqual({});
	});
	it('reports the name, a bad percentage, and the total', () => {
		expect(
			validateBillType({
				name: '',
				portions: [
					{ personId: 1, percent: 'half' },
					{ personId: 2, percent: '50' }
				]
			})
		).toEqual({
			name: 'Enter a name.',
			'portion-1': 'Enter a percentage from 0 to 100, like 33.33.'
		});
		expect(
			validateBillType({
				name: 'Repairs',
				portions: [
					{ personId: 1, percent: '60' },
					{ personId: 2, percent: '30' }
				]
			})
		).toEqual({ portions: 'The percentages must add up to 100%.' });
	});
});

describe('toBillTypeInput', () => {
	it('trims the name and sends basis points', () => {
		expect(
			toBillTypeInput({
				name: ' Mortgage ',
				portions: [
					{ personId: 1, percent: '33.34' },
					{ personId: 2, percent: '66.66' }
				]
			})
		).toEqual({
			name: 'Mortgage',
			portions: [
				{ personId: 1, bp: 3334 },
				{ personId: 2, bp: 6666 }
			]
		});
	});
});

describe('fieldErrors', () => {
	it('puts a message on its field, and any other at the top', () => {
		expect(fieldErrors({ title: 'x', field: 'name', detail: 'Taken.' })).toEqual({
			name: 'Taken.'
		});
		expect(fieldErrors({ title: 'x', field: 'portions', detail: 'No.' })).toEqual({
			portions: 'No.'
		});
		expect(fieldErrors({ title: 'Unprocessable', field: 'other' })).toEqual({
			top: 'Unprocessable'
		});
	});
});
