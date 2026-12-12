import { describe, expect, it } from 'vitest';
import {
	billTypeForm,
	dayLabel,
	evenPortions,
	fieldErrors,
	nameError,
	recurringForm,
	startMonths,
	toBillTypeInput,
	toRecurringInput,
	validateBillType,
	validateRecurring,
	type RecurringForm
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

describe('startMonths', () => {
	it('runs from the current month to 12 months after this month', () => {
		const list = startMonths('2026-11', '2026-12-12');
		expect(list[0]).toBe('2026-11');
		expect(list.at(-1)).toBe('2027-12');
		expect(list).toHaveLength(14);
	});
	it('offers an earlier saved start month on an edit', () => {
		const list = startMonths('2026-11', '2026-11-15', '2026-08');
		expect(list[0]).toBe('2026-08');
		expect(list[1]).toBe('2026-11');
	});
	it('does not repeat a saved start month in range', () => {
		expect(startMonths('2026-11', '2026-11-15', '2026-12')).toHaveLength(13);
	});
	it('stops on a month it cannot read', () => {
		expect(startMonths('bad', '2026-11-15')).toEqual([]);
	});
});

const good: RecurringForm = {
	billTypeId: 3,
	payee: ' Lakeside Lending ',
	payerId: 1,
	amount: '1,850',
	day: '15',
	startMonth: '2026-11'
};

describe('validateRecurring', () => {
	it('accepts a full form', () => expect(validateRecurring(good)).toEqual({}));
	it('reports every missing field', () => {
		expect(
			validateRecurring({
				billTypeId: null,
				payee: ' ',
				payerId: null,
				amount: '',
				day: '',
				startMonth: ''
			})
		).toEqual({
			billTypeId: 'Choose a bill type.',
			payee: 'Enter who is paid.',
			payerId: 'Choose who usually pays.',
			amount: 'Enter an amount like 12.50.',
			day: 'Enter a day from 1 to 31.',
			startMonth: 'Choose the start month.'
		});
	});
	it('takes days 1 to 31 only', () => {
		for (const day of ['0', '32', '1.5', '-1', 'x']) {
			expect(validateRecurring({ ...good, day }).day).toBe('Enter a day from 1 to 31.');
		}
		for (const day of ['1', '31', ' 7 ']) {
			expect(validateRecurring({ ...good, day }).day).toBeUndefined();
		}
	});
	it('limits the payee to 80 characters', () => {
		expect(validateRecurring({ ...good, payee: 'a'.repeat(81) }).payee).toBe(
			'The payee must be at most 80 characters.'
		);
	});
});

describe('toRecurringInput', () => {
	it('sends cents, the day as a number, and the trimmed payee', () => {
		expect(toRecurringInput(good)).toEqual({
			billTypeId: 3,
			payee: 'Lakeside Lending',
			payerId: 1,
			expectedCents: 185000,
			dayOfMonth: 15,
			startMonth: '2026-11'
		});
	});
});

describe('recurringForm', () => {
	const defaults = { billTypeId: 3, payerId: 1, startMonth: '2026-11' };
	it('starts a new bill on day 1 with the defaults', () => {
		expect(recurringForm(null, defaults)).toEqual({
			billTypeId: 3,
			payerId: 1,
			startMonth: '2026-11',
			payee: '',
			amount: '',
			day: '1'
		});
	});
	it('fills an edit from the saved bill', () => {
		const r = {
			id: 5,
			groupId: 7,
			billTypeId: 4,
			payee: 'Lakeside Lending',
			payerId: 2,
			expectedCents: 185050,
			dayOfMonth: 31,
			startMonth: '2026-09',
			stopped: false
		};
		expect(recurringForm(r, defaults)).toEqual({
			billTypeId: 4,
			payee: 'Lakeside Lending',
			payerId: 2,
			amount: '1850.50',
			day: '31',
			startMonth: '2026-09'
		});
	});
});

describe('fieldErrors', () => {
	it('maps server fields to form fields', () => {
		expect(fieldErrors({ title: 'x', field: 'expectedCents', detail: 'Too big.' })).toEqual({
			amount: 'Too big.'
		});
		expect(fieldErrors({ title: 'x', field: 'dayOfMonth', detail: 'Bad day.' })).toEqual({
			day: 'Bad day.'
		});
		expect(fieldErrors({ title: 'x', field: 'startMonth', detail: 'Range.' })).toEqual({
			startMonth: 'Range.'
		});
	});
	it('puts an unknown field at the top', () => {
		expect(fieldErrors({ title: 'Unprocessable', field: 'other' })).toEqual({
			top: 'Unprocessable'
		});
	});
});

describe('dayLabel', () => {
	it('names the day', () => expect(dayLabel(15)).toBe('Day 15 each month'));
});
