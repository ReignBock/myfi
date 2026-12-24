import { afterFinanceDayHelp, lowestPointHelp } from './help.ts';
import { describe, expect, it } from 'vitest';
import {
	chart,
	flags,
	lineChoices,
	lineOf,
	lowestText,
	panelTabs,
	budgetNote,
	latePayFacts,
	moneyIn,
	panelFigures,
	panelTitle,
	payStatus,
	paySourceInput,
	periodText,
	pointItems,
	scheduleText,
	spendingInput,
	upcomingFigures,
	type PaySourceForm
} from './financeDayScreen';

describe('flags', () => {
	it('labels predicted and expected values', () => {
		expect(flags({ predicted: true, expected: false })).toEqual(['Estimate']);
		expect(flags({ predicted: false, expected: true })).toEqual(['Expected']);
		expect(flags({ predicted: true, expected: true })).toEqual(['Estimate', 'Expected']);
		expect(flags({ predicted: false, expected: false })).toEqual([]);
		expect(flags({})).toEqual([]);
	});
});

describe('lowestText', () => {
	it('gives the balance, the date and the cause', () => {
		expect(lowestText({ on: '2027-08-02', balanceCents: 31800, cause: 'Car insurance' })).toBe(
			'$318 on Aug 2, 2027: Car insurance'
		);
		expect(lowestText({ on: '2027-08-02', balanceCents: 31850, cause: 'Car insurance' })).toBe(
			'$318.50 on Aug 2, 2027: Car insurance'
		);
	});

	it('leaves the cause out when nothing was taken off that day', () => {
		expect(lowestText({ on: '2026-12-15', balanceCents: 100000 })).toBe('$1,000 on Dec 15, 2026');
	});

	it('shows a balance below zero with its sign', () => {
		expect(lowestText({ on: '2027-01-02', balanceCents: -20000, cause: 'Rent' })).toBe(
			'-$200 on Jan 2, 2027: Rent'
		);
	});
});

describe('panelTitle', () => {
	const self = { id: 1, name: 'Jordan' };
	it('names Personal and the other people of a shared panel', () => {
		expect(panelTitle({ mine: true, members: [self] }, 1)).toBe('Personal');
		expect(panelTitle({ mine: false, members: [self, { id: 2, name: 'Casey' }] }, 1)).toBe(
			'Shared with Casey'
		);
		expect(
			panelTitle(
				{
					mine: false,
					members: [self, { id: 2, name: 'Casey' }, { id: 3, name: 'Riley' }]
				},
				1
			)
		).toBe('Shared with Casey and Riley');
		expect(
			panelTitle(
				{
					mine: false,
					members: [
						self,
						{ id: 2, name: 'Casey' },
						{ id: 3, name: 'Riley' },
						{ id: 4, name: 'Sam' }
					]
				},
				1
			)
		).toBe('Shared with Casey, Riley and Sam');
	});
});

describe('periodText', () => {
	it('gives the first and last day', () => {
		expect(periodText('2026-12-04', '2026-12-17')).toBe('Dec 4, 2026 to Dec 17, 2026');
		expect(periodText('2026-12-04', '2026-12-17', true)).toBe(
			'Dec 4, 2026 to Dec 17, 2026, so far'
		);
	});
});

describe('budgetNote', () => {
	it('says what is left of the budget, or how far over it is', () => {
		expect(budgetNote(61449, 70000)).toBe('of $700, $85.51 left');
		expect(budgetNote(74000, 70000)).toBe('of $700, $40 over');
		expect(budgetNote(70000, 70000)).toBe('of $700, $0 left');
		expect(budgetNote(100, 0)).toBe('of $0, $1 over');
		expect(budgetNote(4500, undefined)).toBe('Not set');
	});
});

describe('spendingInput', () => {
	it('reads dollars and allows 0', () => {
		expect(spendingInput('700')).toEqual({ cents: 70000 });
		expect(spendingInput('$1,200.50')).toEqual({ cents: 120050 });
		expect(spendingInput('0')).toEqual({ cents: 0 });
		expect(spendingInput(' 0.00 ')).toEqual({ cents: 0 });
	});
	it('refuses a blank or a bad amount', () => {
		expect(spendingInput('')).toEqual({ error: 'Enter a Spending Budget, or 0.' });
		expect(spendingInput('abc')).toEqual({ error: 'Enter an amount like 12.50.' });
		for (const s of ['$', '.', '$.']) expect(spendingInput(s)).toHaveProperty('error');
		expect(spendingInput('$0')).toEqual({ cents: 0 });
		expect(spendingInput('.00')).toEqual({ cents: 0 });
	});
});

describe('payStatus', () => {
	const base = { kind: 'expected' as const, covered: false, overdue: false };
	it('gives coverage as on the overview', () => {
		expect(payStatus({ ...base, covered: true })).toBe('Covered');
		expect(payStatus({ ...base, overdue: true })).toBe('Overdue');
		expect(payStatus(base)).toBe('Not covered');
	});
	it('gives none for an anonymous split bill', () => {
		expect(payStatus({ kind: 'bill', covered: true, overdue: false, bill: {} })).toBe('Covered');
		expect(payStatus({ kind: 'bill', covered: false, overdue: false })).toBe(null);
	});
	it('gives a match as covered', () => {
		expect(payStatus({ kind: 'matched', covered: true, overdue: false })).toBe('Covered');
	});
});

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
		...f
	});

	it('builds the request for each schedule', () => {
		expect(paySourceInput(form({}))).toEqual({
			accountId: 5,
			input: { name: 'Salary', amountCents: 250000, schedule: 'biweekly', startOn: '2026-11-06' }
		});
		expect(paySourceInput(form({ schedule: 'monthly', day1: '15' }))).toEqual({
			accountId: 5,
			input: {
				name: 'Salary',
				amountCents: 250000,
				schedule: 'monthly',
				day1: 15,
				startOn: '2026-11-06'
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
				stoppedOn: '2027-01-01'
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

const points = [
	{
		on: '2026-12-15',
		balanceCents: 100000,
		expected: false,
		predicted: false,
		items: [
			{
				on: '2026-12-15',
				accountId: 7,
				amountCents: -5000,
				label: 'Spending Budget',
				kind: 'spending' as const,
				expected: true,
				predicted: false
			}
		]
	},
	{
		on: '2027-01-15',
		balanceCents: 20000,
		expected: true,
		predicted: false,
		items: [
			{
				on: '2027-01-02',
				accountId: 7,
				amountCents: -120000,
				label: 'Car insurance',
				kind: 'expected' as const,
				expected: true,
				predicted: false
			},
			{
				on: '2027-01-10',
				accountId: 8,
				amountCents: 40000,
				label: 'Salary',
				kind: 'pay' as const,
				expected: true,
				predicted: false
			}
		]
	}
];
const lookAhead = {
	after: { balanceCents: 0, expected: false, predicted: false },
	points,
	lowest: {
		on: '2027-01-02',
		balanceCents: -20000,
		cause: 'Car insurance',
		expected: true,
		predicted: false
	},
	accounts: [
		{
			accountId: 7,
			points: [
				{ on: '2026-12-15', balanceCents: 60000, expected: false, predicted: false },
				{ on: '2027-01-15', balanceCents: -60000, expected: true, predicted: false }
			],
			lowest: {
				on: '2027-01-15',
				balanceCents: -60000,
				cause: 'Car insurance',
				expected: true,
				predicted: false
			}
		},
		{
			accountId: 8,
			points: [
				{ on: '2026-12-15', balanceCents: 40000, expected: false, predicted: false },
				{ on: '2027-01-15', balanceCents: 80000, expected: true, predicted: false }
			],
			lowest: { on: '2026-12-15', balanceCents: 40000, expected: false, predicted: false }
		}
	]
};

describe('lineChoices and lineOf', () => {
	const accounts = [
		{ id: 7, shownName: 'Checking' },
		{ id: 8, shownName: 'Savings' }
	];
	it('offers all accounts, then each line', () => {
		expect(lineChoices(lookAhead, accounts)).toEqual([
			{ value: 'all', label: 'All accounts' },
			{ value: '7', label: 'Checking' },
			{ value: '8', label: 'Savings' }
		]);
		expect(
			lineChoices({ ...lookAhead, accounts: [{ ...lookAhead.accounts[0]!, accountId: 0 }] }, [])
		).toEqual([
			{ value: 'all', label: 'All accounts' },
			{ value: '0', label: 'No checking or savings account' }
		]);
	});
	it('picks the combined line or one account line', () => {
		expect(lineOf(lookAhead, 'all')).toEqual({ points, lowest: lookAhead.lowest });
		expect(lineOf(lookAhead, '8')).toEqual(lookAhead.accounts[1]);
		expect(lineOf(lookAhead, '99')).toEqual({ points, lowest: lookAhead.lowest });
	});
});

describe('pointItems', () => {
	it('gives the combined items, or the items of one account', () => {
		expect(pointItems(lookAhead, 'all', '2027-01-15').map((i) => i.label)).toEqual([
			'Car insurance',
			'Salary'
		]);
		expect(pointItems(lookAhead, '8', '2027-01-15').map((i) => i.label)).toEqual(['Salary']);
		expect(pointItems(lookAhead, 'all', '2030-01-01')).toEqual([]);
	});
});

describe('chart', () => {
	const size = { width: 320, height: 160, pad: 10 };
	it('draws the line through the lowest point, with zero in range', () => {
		const c = chart(points, lookAhead.lowest, size);
		// Three positions by date: Dec 15, Jan 2 (the lowest), Jan 15.
		expect(c.dots.map((d) => d.on)).toEqual(['2026-12-15', '2027-01-15']);
		expect(c.path.startsWith('M10 ')).toBe(true);
		expect(c.path.split(' L').length).toBe(3);
		// Top is the highest balance, bottom the lowest.
		expect(c.dots[0]!.y).toBe(10);
		expect(c.low.y).toBe(150);
		expect(c.low.x).toBeCloseTo(10 + (300 * 18) / 31, 1);
		expect(c.dots[1]!.x).toBe(310);
		// Zero sits between them: 100000 high, -20000 low.
		expect(c.zeroY).toBeCloseTo(10 + (140 * 100000) / 120000, 1);
	});

	it('keeps zero in range when every balance is above it', () => {
		const c = chart(
			[
				{ on: '2026-12-15', balanceCents: 50000 },
				{ on: '2027-01-15', balanceCents: 30000 }
			],
			{ on: '2027-01-15', balanceCents: 30000 },
			size
		);
		expect(c.zeroY).toBe(150);
		expect(c.dots[0]!.y).toBe(10);
	});

	it('draws one point in the middle of a flat line', () => {
		const c = chart(
			[{ on: '2026-12-15', balanceCents: 0 }],
			{ on: '2026-12-15', balanceCents: 0 },
			size
		);
		expect(c.dots).toHaveLength(1);
		expect(c.dots[0]!.x).toBe(160);
	});
});

describe('panelTabs', () => {
	it('names each panel and keys it by its members, Personal first as given', () => {
		const panels = [
			{ mine: true, members: [{ id: 1, name: 'Jordan' }] },
			{
				mine: false,
				members: [
					{ id: 1, name: 'Jordan' },
					{ id: 4, name: 'Casey' }
				]
			}
		];
		expect(panelTabs(panels, 1)).toEqual([
			{ id: 'mine', label: 'Personal' },
			{ id: '1-4', label: 'Shared with Casey' }
		]);
	});
});

describe('upcomingFigures', () => {
	const day = {
		balance: { on: '2027-01-01', balanceCents: -5000, expected: true, predicted: false },
		toPayCents: 43000,
		unknownCount: 0,
		payCents: 0,
		pay: [],
		expected: true,
		predicted: true
	};

	it('shows the balance that day and the total to pay', () => {
		expect(upcomingFigures(day)).toEqual([
			{
				label: 'Balance on Jan 1, 2027',
				value: '-$50.00',
				tag: 'Expected',
				note: "After that day's pay, bills and Spending Budget"
			},
			{ label: 'To pay', value: '$430.00', tag: 'Estimate' }
		]);
	});

	it('counts the amounts the total leaves out', () => {
		expect(upcomingFigures({ ...day, unknownCount: 1 })[1]?.note).toBe(
			'Plus 1 amount not known yet'
		);
		expect(upcomingFigures({ ...day, unknownCount: 2 })[1]?.note).toBe(
			'Plus 2 amounts not known yet'
		);
	});
});

describe('moneyIn', () => {
	it('adds the pay still expected to what arrived, and says how much', () => {
		expect(moneyIn(5000)).toEqual({ cents: 5000 });
		expect(moneyIn(5000, { payCents: 0 })).toEqual({ cents: 5000 });
		expect(moneyIn(5000, { payCents: 250000 })).toEqual({
			cents: 255000,
			note: '$2,500 still expected'
		});
	});
});

describe('latePayFacts', () => {
	it('says when the balances stopped counting it', () => {
		const l = { amountCents: 250000, expected: true, deposits: [] };
		expect(latePayFacts(l, 'Everyday')).toEqual(['$2,500', 'Everyday']);
		expect(latePayFacts({ ...l, expected: false }, 'Everyday')).toEqual([
			'$2,500',
			'Everyday',
			'No longer counted in the balance'
		]);
		expect(latePayFacts({ ...l, expected: false, deposits: [1] }, 'Everyday')).toEqual([
			'$2,500',
			'Everyday'
		]);
	});
});

describe('panelFigures', () => {
	const point = (on: string, balanceCents: number, over: object = {}) => ({
		on,
		balanceCents,
		expected: false,
		predicted: false,
		...over
	});

	it('shows the balance after this finance day and the lowest point with its cause', () => {
		const f = panelFigures({
			after: { balanceCents: 480000, expected: false, predicted: false },
			points: [point('2026-12-20', 500000), point('2027-01-01', 120000)],
			lowest: point('2027-01-01', 120000, { cause: 'Rent', predicted: true }),
			accounts: []
		});
		expect(f).toEqual([
			{ label: 'After this finance day', value: '$4,800.00', help: afterFinanceDayHelp },
			{
				label: 'Lowest point',
				value: '$1,200.00',
				help: lowestPointHelp(120000),
				note: 'Jan 1, 2027: Rent',
				tag: 'Estimate'
			}
		]);
	});

	it('tags a lowest point that waits on an expected item', () => {
		const f = panelFigures({
			after: { balanceCents: 480000, expected: true, predicted: false },
			points: [point('2026-12-20', 500000)],
			lowest: point('2027-01-01', -20000, { cause: 'Car insurance', expected: true }),
			accounts: []
		});
		expect(f[1]).toEqual({
			label: 'Lowest point',
			value: '-$200.00',
			help: lowestPointHelp(-20000),
			note: 'Jan 1, 2027: Car insurance',
			tag: 'Expected'
		});
	});

	it('shows nothing without a look-ahead', () => {
		expect(panelFigures(undefined)).toEqual([]);
	});
});
