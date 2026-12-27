import { describe, expect, it } from 'vitest';
import {
	incomeFigures,
	paySourceInput,
	previewQuery,
	scheduleText,
	type PaySourceForm
} from './income.ts';

describe('scheduleText', () => {
	it('describes each schedule', () => {
		expect(scheduleText({ schedule: 'weekly', startOn: '2026-11-06' })).toBe(
			'Every week from Nov 6, 2026'
		);
		expect(scheduleText({ schedule: 'biweekly', startOn: '2026-11-06' })).toBe(
			'Every two weeks from Nov 6, 2026'
		);
		expect(
			scheduleText({ schedule: 'semimonthly', day1: 1, day2: 15, startOn: '2026-11-01' })
		).toBe('On the 1st and 15th from Nov 1, 2026');
		expect(scheduleText({ schedule: 'monthly', day1: 31, startOn: '2026-11-30' })).toBe(
			'On the 31st from Nov 30, 2026'
		);
		expect(
			scheduleText({
				schedule: 'monthly',
				day1: 1,
				startOn: '2026-11-01',
				stoppedOn: '2027-03-01'
			})
		).toBe('On the 1st from Nov 1, 2026, until Mar 1, 2027');
	});
});

describe('paySourceInput', () => {
	const form = (f: Partial<PaySourceForm>): PaySourceForm => ({
		accountId: 5,
		name: 'Salary',
		amount: '2500',
		schedule: 'biweekly',
		day1: '',
		day2: '',
		startOn: '2026-11-06',
		stoppedOn: '',
		closedDay: 'before',
		...f
	});

	it('builds the request for each schedule', () => {
		expect(paySourceInput(form({}))).toEqual({
			accountId: 5,
			input: {
				name: 'Salary',
				amountCents: 250000,
				schedule: 'biweekly',
				startOn: '2026-11-06',
				closedDay: 'before'
			}
		});
		expect(paySourceInput(form({ schedule: 'monthly', day1: '15' }))).toEqual({
			accountId: 5,
			input: {
				name: 'Salary',
				amountCents: 250000,
				schedule: 'monthly',
				day1: 15,
				startOn: '2026-11-06',
				closedDay: 'before'
			}
		});
		expect(
			paySourceInput(
				form({ schedule: 'semimonthly', day1: '1', day2: '15', stoppedOn: '2027-01-01' })
			)
		).toEqual({
			accountId: 5,
			input: {
				name: 'Salary',
				amountCents: 250000,
				schedule: 'semimonthly',
				day1: 1,
				day2: 15,
				startOn: '2026-11-06',
				stoppedOn: '2027-01-01',
				closedDay: 'before'
			}
		});
	});

	it('marks each field that is wrong', () => {
		expect(paySourceInput(form({ name: ' ', amount: '0', startOn: '', accountId: null }))).toEqual({
			errors: {
				accountId: 'Choose the account the pay arrives in.',
				name: 'Enter a name.',
				amount: 'The amount must be more than $0.',
				startOn: 'Enter the first pay date.'
			}
		});
		expect(paySourceInput(form({ schedule: 'monthly', day1: '32' }))).toEqual({
			errors: { day1: 'Choose a day from 1 to 31.' }
		});
		expect(paySourceInput(form({ schedule: 'semimonthly', day1: '15', day2: '15' }))).toEqual({
			errors: { day2: 'Choose a different second day.' }
		});
		expect(paySourceInput(form({ stoppedOn: '2026-11-06' }))).toEqual({
			errors: { stoppedOn: 'The last day must be after the first pay date.' }
		});
	});
});

describe('previewQuery', () => {
	const form: PaySourceForm = {
		accountId: null,
		name: '',
		amount: '',
		schedule: 'monthly',
		day1: '20',
		day2: '',
		startOn: '2026-12-01',
		stoppedOn: '',
		closedDay: 'after'
	};
	it('needs the schedule only', () => {
		expect(previewQuery(form)).toEqual({
			schedule: 'monthly',
			day1: 20,
			startOn: '2026-12-01',
			closedDay: 'after'
		});
	});
	it('waits for the values the schedule needs', () => {
		expect(previewQuery({ ...form, day1: '' })).toBe(null);
		expect(previewQuery({ ...form, startOn: '' })).toBe(null);
	});
});

describe('incomeFigures', () => {
	const source = (name: string, amountCents: number, on?: string) => ({
		paySource: {
			id: 1,
			accountId: 1,
			name,
			amountCents,
			schedule: 'weekly' as const,
			startOn: '2026-01-01',
			closedDay: 'before' as const
		},
		accountName: 'Everyday',
		canEdit: true,
		...(on ? { next: { on } } : {})
	});
	it('adds up all the pay of the next date', () => {
		const [next, month] = incomeFigures({
			sources: [
				source('Salary', 250000, '2026-12-18'),
				source('Tips', 4050, '2026-12-18'),
				source('Side work', 40000, '2026-12-24'),
				source('Old job', 10000)
			],
			monthCents: 540000,
			monthCount: 3
		});
		expect(next).toMatchObject({
			value: '$2,540.50',
			note: 'Dec 18, 2026: Salary, Tips'
		});
		expect(month).toMatchObject({ label: 'This month', value: '$5,400.00', note: '3 payments' });
	});
	it('leaves out the next pay when everything ended', () => {
		const figures = incomeFigures({
			sources: [source('Old job', 10000)],
			monthCents: 10000,
			monthCount: 1
		});
		expect(figures.map((f) => f.label)).toEqual(['This month']);
		expect(figures[0]!.note).toBe('1 payment');
	});
});
