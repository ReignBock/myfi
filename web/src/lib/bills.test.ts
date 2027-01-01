import { describe, expect, it } from 'vitest';
import {
	billForm,
	billOfTransaction,
	billProblem,
	dateWindow,
	billRows,
	dueId,
	dueNote,
	olderBills,
	paidSteps,
	stoppedBills,
	dueForm,
	dueNamed,
	lastPaid,
	leftToPayThisMonth,
	otherCurrencies,
	mergeBillForm,
	mergeSums,
	moneyUnit,
	commentsShared,
	newSplit,
	offersAmount,
	overdueTotal,
	paidAmount,
	payingAccounts,
	repeatLine,
	splitFormOf,
	splitText,
	statusText,
	toBillInput,
	toDueInput,
	toSplitInput,
	validateBill,
	validateDue,
	validateSplit,
	type BillDetail,
	type BillDue,
	type BillSummary
} from './bills';
import { currentPortions } from './portions';

const today = '2026-12-26';
const none = {
	change: false,
	pickPaidFrom: false,
	stop: false,
	remove: false,
	split: false,
	endSplit: false,
	moveToAccount: false,
	autoConfirm: false,
	history: true
};

function due(on: string, cents: number, over: Partial<BillDue> = {}): BillDue {
	const status = over.status ?? (on < today ? 'overdue' : 'notPaid');
	return {
		scheduledOn: on,
		dueOn: on,
		expectedCents: cents,
		leftCents: status === 'overdue' || status === 'notPaid' ? cents : 0,
		currency: 'USD',
		status,
		comment: '',
		transactions: [],
		settled: false,
		can: { change: true, portions: false, payer: false, handled: true, remove: false },
		...over
	};
}

let ids = 0;
function bill(
	name: string,
	on: string,
	cents: number,
	left: number,
	over: Partial<BillSummary> = {}
): BillSummary {
	const next = due(on, cents);
	const late = next.status === 'overdue';
	return {
		id: ++ids,
		revision: 3,
		kind: 'bill',
		name,
		nameHidden: false,
		currency: 'USD',
		dueCurrencies: ['USD'],
		place: 'upcoming',
		expectedCents: cents,
		repeat: 'monthly',
		firstOn: on,
		paidFromAccountId: 20,
		paidFromName: 'Everyday',
		next,
		overdueCount: late ? 1 : 0,
		overdueCents: late ? cents : 0,
		leftThisMonthCents: left,
		can: none,
		...over
	};
}

const household = {
	groupId: 5,
	groupName: 'Household',
	billTypeId: 10,
	payerId: 1,
	portions: [
		{ personId: 1, bp: 5000 },
		{ personId: 2, bp: 5000 }
	],
	fromOn: '2027-01-01'
};

// A family's bills on December 26, out of order.
const sketch = [
	bill('Car insurance', '2027-12-21', 120000, 0, {
		repeat: 'yearly',
		paidFromName: 'Bills Checking'
	}),
	bill('Rent', '2027-01-01', 185000, 0, { split: household }),
	bill('Phone', '2026-12-30', 6500, 6500),
	bill('Car loan', '2027-01-05', 43033, 0, { kind: 'loan' }),
	bill('Student loan', '2026-12-18', 18750, 18750, { kind: 'loan' })
];

describe('billRows', () => {
	it('shows the overdue bill first, then the others by date', () => {
		const rows = billRows(sketch);
		expect(
			rows.map((r) => [r.name, r.dueOn, r.amountCents, r.paidFrom, r.split, r.status])
		).toEqual([
			['Student loan', '2026-12-18', 18750, 'Everyday', '', 'overdue'],
			['Phone', '2026-12-30', 6500, 'Everyday', '', 'notPaid'],
			['Rent', '2027-01-01', 185000, 'Everyday', 'Household 50/50', 'notPaid'],
			['Car loan', '2027-01-05', 43033, 'Everyday', '', 'notPaid'],
			['Car insurance', '2027-12-21', 120000, 'Bills Checking', '', 'notPaid']
		]);
	});

	it('orders one date by name, and puts a bill with nothing due last', () => {
		const list = [
			bill('Card', '2027-01-01', 0, 0, { next: undefined, expectedCents: undefined }),
			bill('Water', '2027-01-01', 1000, 0),
			bill('Internet', '2027-01-01', 1000, 0)
		];
		const rows = billRows(list);
		expect(rows.map((r) => r.name)).toEqual(['Internet', 'Water', 'Card']);
		expect(rows[2]).toMatchObject({ dueOn: null, status: null, amountCents: null });
	});

	it('puts the amount of the due date before that of the bill', () => {
		const b = bill('Power', '2027-01-01', 9900, 0, { expectedCents: 9000 });
		expect(billRows([b])[0]!.amountCents).toBe(9900);
	});

	it('counts the overdue dates and what is paid of the oldest', () => {
		const b = bill('Student loan', '2026-11-18', 18750, 37500, {
			overdueCount: 2,
			next: due('2026-11-18', 18750, { leftCents: 13750 })
		});
		expect(billRows([b])[0]).toMatchObject({ overdueCount: 2, paidCents: 5000 });
	});

	it('leaves out a bill with nothing left to pay for good', () => {
		const stopped = { stoppedOn: '2026-12-10', repeat: 'monthly' as const };
		const list = [
			bill('Dentist', '2026-10-02', 9000, 0, { place: 'paid', next: undefined }),
			bill('Gym', '2025-01-05', 4000, 0, { ...stopped, place: 'stopped', next: undefined }),
			bill('Pool', '2026-12-05', 4000, 4000, stopped)
		];
		expect(billRows(list).map((r) => r.name)).toEqual(['Pool']);
		expect(stoppedBills(list).map((r) => [r.name, r.on])).toEqual([
			['Gym', '2026-12-10'],
			['Pool', '2026-12-10']
		]);
	});

	it('lists the older bills by their last due date, the newest first', () => {
		const older = (on: string) => ({ place: 'older' as const, lastDueOn: on, next: undefined });
		const list = [
			bill('Roof', '2024-03-02', 9000, 0, older('2024-03-02')),
			bill('Dentist', '2025-10-02', 9000, 0, older('2025-10-02')),
			bill('Rent', '2027-01-01', 185000, 0)
		];
		expect(olderBills(list).map((r) => r.name)).toEqual(['Dentist', 'Roof']);
		expect(billRows(list).map((r) => r.name)).toEqual(['Rent']);
	});

	it('lists the stopped bills by the day they stopped, the newest first', () => {
		const list = [
			bill('Gym', '2025-01-05', 4000, 0, { stoppedOn: '2025-06-01' }),
			bill('Pool', '2025-01-05', 4000, 0, { stoppedOn: '2026-06-01' }),
			bill('Rent', '2027-01-01', 185000, 0)
		];
		expect(stoppedBills(list).map((r) => r.name)).toEqual(['Pool', 'Gym']);
	});
});

describe('a payment of a card for no due date', () => {
	it('is told apart from others of its day', () => {
		const pay = (paymentNumber?: number) => ({ scheduledOn: '2026-11-18', paymentNumber });
		expect(new Set([pay(), pay(1), pay(2)].map(dueId)).size).toBe(3);
		expect(dueNote(pay(2))).toBe('Paid on this day');
		expect(dueNote({ payoff: true, promotionName: 'Sofa' })).toBe('Payoff of Sofa');
		expect(dueNote(pay())).toBe('');
	});
});

describe('paidSteps', () => {
	it('stops at the first and the last month', () => {
		expect(paidSteps('2026-11', '2026-01', '2026-12')).toEqual({
			earlier: '2026-10',
			later: '2026-12'
		});
		expect(paidSteps('2026-01', '2026-01', '2026-12')).toEqual({ later: '2026-02' });
		expect(paidSteps('2026-12', '2026-01', '2026-12')).toEqual({ earlier: '2026-11' });
		expect(paidSteps('2026-12', '2026-12', '2026-12')).toEqual({});
	});

	it('goes to the nearest one from a month outside them', () => {
		expect(paidSteps('2030-01', '2026-01', '2026-12')).toEqual({ earlier: '2026-12' });
		expect(paidSteps('2026-01', '2026-06', '2026-12')).toEqual({ later: '2026-06' });
	});
});

describe('totals', () => {
	const euro = bill('Villa', '2026-12-20', 8000, 8000, { currency: 'EUR' });

	it('leaves the student loan and the phone to pay on December 26', () => {
		expect(leftToPayThisMonth(sketch)).toBe(25250);
		expect(overdueTotal(sketch)).toBe(18750);
		expect(otherCurrencies(sketch, 'overdueCents')).toBeUndefined();
	});

	it('adds up US dollars only', () => {
		expect(leftToPayThisMonth([...sketch, euro])).toBe(25250);
		expect(overdueTotal([...sketch, euro])).toBe(18750);
	});

	it('names what is open in other currencies', () => {
		const euros = [euro, bill('Boat', '2026-12-28', 1000, 1000, { currency: 'EUR' })];
		const crown = bill('Cabin', '2026-12-20', 700, 700, { currency: 'DKK' });
		expect(otherCurrencies([...euros, crown], 'leftThisMonthCents')).toBe('Plus 7 DKK, 90 EUR');
		expect(otherCurrencies([...euros, crown], 'overdueCents')).toBe('Plus 7 DKK, 80 EUR');
	});

	it('counts the dollars of a split that ended on a bill in another currency', () => {
		const kept = {
			...due('2026-12-10', 6500, { currency: 'USD' })
		};
		const b = {
			...sketch[0]!,
			currency: 'EUR',
			next: kept,
			overdueCents: 0,
			leftThisMonthCents: 700,
			sharedOverdueCents: 6500,
			sharedLeftThisMonthCents: 6500
		};
		expect(overdueTotal([b])).toBe(6500);
		expect(leftToPayThisMonth([b])).toBe(6500);
		expect(otherCurrencies([b], 'leftThisMonthCents')).toBe('Plus 7 EUR');
		expect(billRows([b])[0]).toMatchObject({ amountCents: 6500, currency: 'USD' });
	});

	it('is nothing without bills', () => {
		expect(leftToPayThisMonth([])).toBe(0);
		expect(overdueTotal([])).toBe(0);
	});
});

describe('words', () => {
	it('names a split by its group and percentages', () => {
		expect(splitText(household)).toBe('Household 50/50');
		expect(
			splitText({
				groupName: 'Trip',
				portions: [
					{ personId: 1, bp: 3333 },
					{ personId: 2, bp: 6667 }
				]
			})
		).toBe('Trip 33.33/66.67');
	});

	it.each([
		['monthly', '2026-01-21', 'Monthly on the 21st'],
		['monthly', '2026-01-02', 'Monthly on the 2nd'],
		['monthly', '2026-01-12', 'Monthly on the 12th'],
		['monthly', '2026-01-23', 'Monthly on the 23rd'],
		['monthly', '2026-01-31', 'Monthly on the 31st'],
		['yearly', '2026-12-21', 'Yearly on December 21'],
		['never', '2026-12-21', 'Does not repeat']
	] as const)('says how a %s bill of %s repeats', (repeat, firstOn, said) => {
		expect(repeatLine({ repeat, firstOn })).toBe(said);
	});

	it('says the day a bill keeps when its first date is in a shorter month', () => {
		const b = { firstOn: '2027-02-28', dueDay: 31 };
		expect(repeatLine({ ...b, repeat: 'monthly' })).toBe('Monthly on the 31st');
		expect(repeatLine({ ...b, repeat: 'yearly' })).toBe('Yearly on February 28');
	});

	it('says nothing about a repeat it does not know', () => {
		expect(repeatLine({ firstOn: '2026-12-21' })).toBeNull();
	});

	it('says what was paid of an unpaid due date', () => {
		expect(statusText('overdue', 0, 'USD')).toBe('Overdue');
		expect(statusText('overdue', 5000, 'USD', '2026-09-10')).toBe(
			'Overdue since Sep 10, 2026, $50 paid'
		);
		expect(statusText('notPaid', 5000, 'USD')).toBe('Not paid yet, $50 paid');
		expect(statusText('handled', 0, 'USD')).toBe('Paid another way');
	});
});

function detail(over: Partial<BillDetail> = {}): BillDetail {
	return {
		...bill('City Utilities', '2026-12-21', 13840, 13840),
		moveTo: [],
		firstOn: '2026-01-21',
		can: { ...none, change: true },
		dues: [
			due('2026-10-21', 13000, { status: 'paid', actualCents: 13100 }),
			due('2026-11-21', 13840, { status: 'handled' }),
			due('2026-12-21', 13840),
			due('2027-01-21', 13840)
		],
		people: [],
		...over
	};
}

describe('due dates', () => {
	it('tells a payoff from the payment of the same day', () => {
		const payoff = due('2027-01-05', 100, { payoff: true, promotionId: 4 });
		expect(dueId(payoff)).not.toBe(dueId(due('2027-01-05', 100)));
	});

	it('finds the newest paid one and its amount', () => {
		const dues = detail().dues;
		expect(lastPaid(dues)?.dueOn).toBe('2026-11-21');
		expect(lastPaid(dues.slice(2))).toBeNull();
		expect(paidAmount(dues[0]!)).toBe(13100);
		expect(paidAmount(dues[1]!)).toBeNull();
		expect(paidAmount(due('2026-10-05', 500, { status: 'paid' }))).toBe(500);
	});
});

describe('payingAccounts', () => {
	type Account = Parameters<typeof payingAccounts>[0][number];
	const account = (id: number, kind: string, over = {}) =>
		({ id, kind, rights: 'owner', hidden: false, currency: 'USD', ...over }) as Account;
	const list = [
		account(1, 'checking'),
		account(2, 'card'),
		account(3, 'loan'),
		account(4, 'savings', { rights: 'view' }),
		account(5, 'savings', { currency: 'EUR' }),
		account(6, 'checking', { hidden: true })
	];

	it('offers what the person can edit for a bill of their own', () => {
		expect(payingAccounts(list, false, null).map((a) => a.id)).toEqual([1, 2, 5]);
	});

	it('offers checking and savings in US dollars for a split', () => {
		expect(payingAccounts(list, true, null).map((a) => a.id)).toEqual([1]);
	});

	it('keeps the one it has now', () => {
		expect(payingAccounts(list, true, 6).map((a) => a.id)).toEqual([1, 6]);
	});
});

const members = [
	{ id: 1, name: 'Jordan' },
	{ id: 2, name: 'Casey' }
];
const type = (id: number, useCount: number, archived = false) => ({
	id,
	groupId: 5,
	name: `Type ${id}`,
	portions: household.portions,
	archived,
	useCount,
	revision: 0
});
const types = [type(10, 1), type(11, 9), type(12, 20, true)] as Parameters<typeof newSplit>[1];
const group = { id: 5, members };

describe('billForm', () => {
	it('starts monthly and private for a person with accounts', () => {
		expect(billForm(null, today)).toMatchObject({
			name: '',
			amount: '',
			date: today,
			repeat: 'monthly',
			paid: false,
			splitOn: false
		});
	});

	it('starts split and paid once for a person with no accounts', () => {
		expect(billForm(null, today, true)).toMatchObject({ splitOn: true, repeat: 'never' });
	});

	it('shows a bill with its next due date', () => {
		expect(billForm(detail(), today)).toMatchObject({
			name: 'City Utilities',
			amount: '138.40',
			date: '2027-01-21',
			repeat: 'monthly',
			paidFromAccountId: 20,
			splitOn: false
		});
	});

	it('shows the one date of a bill that does not repeat', () => {
		const b = detail({ repeat: 'never', firstOn: '2026-12-21', dues: [due('2026-12-21', 13840)] });
		expect(billForm(b, today).date).toBe('2026-12-21');
	});

	it('shows what was paid of a bill with no expected amount', () => {
		const paid = due('2026-12-10', 0, {
			status: 'paid',
			expectedCents: undefined,
			actualCents: 9120
		});
		const b = detail({ repeat: 'never', expectedCents: undefined, dues: [paid] });
		expect(billForm(b, today).amount).toBe('91.20');
		// What was paid in another currency is no amount of this bill.
		const euros = { ...b, dues: [{ ...paid, currency: 'EUR' }] };
		expect(billForm(euros, today).amount).toBe('');
	});

	it('keeps what was typed over a bill that changed meanwhile', () => {
		const shown = billForm(detail(), today);
		const typed = { ...shown, date: '2027-01-25' };
		const fresh = billForm(detail({ name: 'Utilities', revision: 4 }), today);
		expect(mergeBillForm(typed, shown, fresh)).toEqual({ ...fresh, date: '2027-01-25' });
	});
});

describe('mergeSums', () => {
	const sum = (amount: string) => ({ amount, actual: '' });
	const shown = { USD: sum('65.00') };

	it('keeps an amount that was typed, and takes the new one for one that was not', () => {
		const fresh = { USD: sum('70.00') };
		expect(mergeSums({ USD: sum('150') }, shown, fresh)).toEqual({ USD: sum('150') });
		expect(mergeSums(shown, shown, fresh)).toEqual(fresh);
	});

	it('moves no amount to the currency that the bill has now', () => {
		const fresh = { EUR: sum('45.00') };
		expect(mergeSums(shown, shown, fresh)).toEqual(fresh);
		expect(mergeSums({ USD: sum('150') }, shown, fresh)).toEqual({
			USD: sum('150'),
			EUR: sum('45.00')
		});
		expect(mergeSums({ ...shown, EUR: sum('50') }, shown, fresh)).toEqual({ EUR: sum('50') });
	});
});

describe('validateBill', () => {
	const good = { ...billForm(null, today), name: 'Phone', amount: '65' };

	it('accepts a name and an amount', () => {
		expect(validateBill(good)).toEqual({});
	});

	it('names each field that is missing', () => {
		const f = { ...good, name: ' ', amount: '', date: '', paid: true, splitOn: true };
		expect(Object.keys(validateBill(f)).sort()).toEqual([
			'actual',
			'amount',
			'date',
			'name',
			'split'
		]);
	});

	it('refuses a long name and a far date', () => {
		const errors = validateBill({ ...good, name: 'x'.repeat(81), date: '2028-01-01' });
		expect(errors.name).toBe('A name is 1 to 80 characters.');
		expect(errors.date).toBe('The date must be from Dec 26, 2024 to Dec 26, 2027.');
	});

	it('takes the date a bill has, however old', () => {
		const b = detail({ repeat: 'never', firstOn: '2020-01-01', dues: [] });
		expect(validateBill(billForm(b, today))).toEqual({});
	});

	it('checks own percentages only', () => {
		const split = { ...newSplit(group, types, 1), portions: [{ personId: 1, percent: '60' }] };
		expect(validateSplit(split)).toEqual({});
		expect(validateSplit({ ...split, own: true })).toEqual({
			portions: 'The percentages must add up to 100%.'
		});
		expect(validateBill({ ...good, splitOn: true, split: { ...split, own: true } })).toEqual({
			portions: 'The percentages must add up to 100%.'
		});
	});
});

describe('toBillInput', () => {
	it('sends a private bill', () => {
		const f = { ...billForm(null, today), name: ' Phone ', amount: '65' };
		expect(toBillInput({ ...f, paidFromAccountId: 20 })).toEqual({
			name: 'Phone',
			expectedCents: 6500,
			firstOn: today,
			repeat: 'monthly',
			paidFromAccountId: 20
		});
	});

	it('sends an already paid bill with its split', () => {
		const f = {
			...billForm(null, today, true),
			name: 'Groceries',
			amount: '80',
			paid: true,
			actual: '82.50',
			split: newSplit(group, types, 2)
		};
		expect(toBillInput(f)).toEqual({
			name: 'Groceries',
			expectedCents: 8000,
			firstOn: today,
			repeat: 'never',
			actualCents: 8250,
			split: { groupId: 5, billTypeId: 11, payerId: 2 }
		});
	});

	it('leaves out a split that is off', () => {
		const f = { ...billForm(null, today), name: 'Phone', amount: '65' };
		expect(toBillInput({ ...f, split: newSplit(group, types, 1) }).split).toBeUndefined();
	});

	it('keeps the first due date while the date and repeat stay', () => {
		const f = billForm(detail(), today);
		expect(toBillInput({ ...f, amount: '150' })).toEqual({
			name: 'City Utilities',
			expectedCents: 15000,
			firstOn: '2026-01-21',
			repeat: 'monthly',
			paidFromAccountId: 20,
			revision: 3
		});
	});

	it('sends the date shown once the date or the repeat changes', () => {
		const f = billForm(detail(), today);
		expect(toBillInput({ ...f, date: '2027-01-25' }).firstOn).toBe('2027-01-25');
		expect(toBillInput({ ...f, repeat: 'never' })).toMatchObject({
			firstOn: '2027-01-21',
			repeat: 'never'
		});
	});
});

describe('split form', () => {
	it('starts with the most used bill type and the person as payer', () => {
		expect(newSplit(group, types, 2, '2027-01-21')).toEqual({
			groupId: 5,
			billTypeId: 11,
			payerId: 2,
			own: false,
			portions: [
				{ personId: 1, percent: '50' },
				{ personId: 2, percent: '50' }
			],
			fromOn: '2027-01-21'
		});
	});

	it('says that the group will see comments', () => {
		const dues = [
			due('2026-12-15', 100, { comment: 'Late fee' }),
			due('2026-11-15', 100),
			due('2026-10-15', 100, { comment: 'Two months' })
		];
		expect(commentsShared(dues, '2026-10-15')).toBe(
			'The group will see the comments on 2 due dates.'
		);
		expect(commentsShared(dues, '2026-11-15')).toMatch(
			/^The group will see the comment on .*15.*\.$/
		);
		expect(commentsShared(dues, '2026-12-16')).toBeUndefined();
	});

	it('shows the split a bill has, with its own percentages', () => {
		const portions = [
			{ personId: 1, bp: 2500 },
			{ personId: 2, bp: 7500 }
		];
		const f = splitFormOf({ ...household, portions }, group, types);
		expect(f).toMatchObject({ groupId: 5, billTypeId: 10, payerId: 1, own: true, fromOn: '' });
		expect(toSplitInput(f)).toEqual({ groupId: 5, billTypeId: 10, payerId: 1, portions });
		expect(splitFormOf(household, group, types).own).toBe(false);
	});
});

describe('billProblem', () => {
	it.each([
		['expectedCents', 'amount'],
		['firstOn', 'date'],
		['actualCents', 'actual'],
		['paidFromAccountId', 'paidFromAccountId'],
		['payerId', 'payerId'],
		['something', 'top'],
		[undefined, 'top']
	])('puts %s on %s', (field, at) => {
		expect(billProblem({ field, detail: 'No.', title: 'Bad' })).toEqual({ [at]: 'No.' });
	});
});

describe('one due date', () => {
	const entry = {
		entryId: 7,
		groupId: 5,
		billTypeId: 10,
		billTypeName: 'Household',
		name: 'City Utilities',
		payerId: 1,
		date: '2026-12-21',
		month: '2026-12',
		comment: '',
		overdue: false,
		portions: household.portions
	};
	const was = dueForm(due('2026-12-21', 13840, { comment: 'Cold month', entry }), members, today);

	it('shows the share of someone who left until the percentages change', () => {
		const portions = [
			{ personId: 1, bp: 5000 },
			{ personId: 2, bp: 2500 },
			{ personId: 9, bp: 2500 }
		];
		const people = [{ id: 9, name: 'Riley' }];
		const own = { ...entry, portions };
		const f = dueForm(due('2026-12-21', 13840, { entry: own }), members, today, people);
		expect(f.portions.at(-1)).toEqual({ personId: 9, percent: '25', former: 'Riley' });
		expect(validateDue(f, f)).toEqual({});
		expect(toDueInput(f, f)).toEqual({});
		const typed = { ...f, portions: currentPortions(f.portions) };
		typed.portions[1] = { personId: 2, percent: '50' };
		expect(validateDue(typed, f)).toEqual({});
		expect(toDueInput(typed, f).portions).toEqual([
			{ personId: 1, bp: 5000 },
			{ personId: 2, bp: 5000 }
		]);
	});

	it('sends nothing that did not change', () => {
		expect(toDueInput(was, was)).toEqual({});
	});

	it('sends each change alone', () => {
		expect(toDueInput({ ...was, date: '2026-12-28' }, was)).toEqual({ dueOn: '2026-12-28' });
		expect(toDueInput({ ...was, amount: '140' }, was)).toEqual({ expectedCents: 14000 });
		expect(toDueInput({ ...was, actual: '141.5' }, was)).toEqual({ actualCents: 14150 });
		expect(toDueInput({ ...was, comment: '' }, was)).toEqual({ comment: '' });
		const portions = [
			{ personId: 1, percent: '40' },
			{ personId: 2, percent: '60' }
		];
		expect(toDueInput({ ...was, portions }, was)).toEqual({
			portions: [
				{ personId: 1, bp: 4000 },
				{ personId: 2, bp: 6000 }
			]
		});
	});

	it('clears an actual amount that was removed', () => {
		const paid = { ...was, actual: '138.40' };
		expect(toDueInput({ ...paid, actual: '' }, paid)).toEqual({ clearActual: true });
	});

	it('checks only what changed', () => {
		expect(validateDue(was, was)).toEqual({});
		const bad = {
			...was,
			date: '2030-01-01',
			amount: '',
			actual: 'x',
			comment: 'x'.repeat(501),
			portions: [{ personId: 1, percent: '40' }]
		};
		expect(Object.keys(validateDue(bad, was)).sort()).toEqual([
			'actual',
			'amount',
			'comment',
			'date',
			'portions'
		]);
	});
});

describe('offersAmount', () => {
	it('asks above 1% on a private bill', () => {
		expect(offersAmount(detail(), 13978)).toBe(false);
		expect(offersAmount(detail(), 13979)).toBe(true);
		expect(offersAmount(detail(), 13840)).toBe(false);
	});

	it('asks at any difference on a split bill', () => {
		expect(offersAmount(detail({ split: household }), 13841)).toBe(true);
	});

	it('never asks for one that does not repeat or cannot change', () => {
		expect(offersAmount(detail({ repeat: 'never' }), 20000)).toBe(false);
		expect(offersAmount(detail({ can: none }), 20000)).toBe(false);
		expect(offersAmount(detail(), undefined)).toBe(false);
	});
});

describe('dueNamed', () => {
	it('finds the overdue one of two on one day', () => {
		const paid = due('2026-12-10', 5000, { status: 'paid' });
		const payoff = due('2026-12-10', 80000, { payoff: true, promotionId: 2 });
		const next = due('2027-01-10', 5000);
		expect(dueNamed([paid, payoff, next], '2026-12-10')).toBe(payoff);
		expect(dueNamed([paid, payoff, next], '2027-01-10')).toBe(next);
		expect(dueNamed([paid], '2026-11-10')).toBeNull();
		const extra = { ...paid, paymentNumber: 2 };
		expect(dueNamed([paid, extra], '2026-12-10')).toBe(paid);
		expect(dueNamed([paid, extra], '2026-12-10', 2)).toBe(extra);
	});
});

describe('moneyUnit', () => {
	it('is a dollar sign for US dollars only', () => {
		expect([moneyUnit('USD'), moneyUnit('EUR')]).toEqual(['$', 'EUR']);
	});
});

describe('validateSplit', () => {
	it('refuses a split without a group or a bill type', () => {
		expect(validateSplit(null)).toEqual({ split: 'Choose the group.' });
		const alone = { id: 1, members: [{ id: 1, name: 'Jordan' }] };
		expect(validateSplit(newSplit(alone, [], 1))).toEqual({ billTypeId: 'Choose a bill type.' });
	});
});

describe('billOfTransaction', () => {
	it('starts on what the transaction was, repeating, paid from its account', () => {
		const t = {
			accountId: 4,
			amountCents: -4567,
			postedOn: '2026-12-03',
			description: '  PHONE CO '
		};
		expect(billOfTransaction(t, today)).toMatchObject({
			name: 'PHONE CO',
			amount: '45.67',
			date: '2026-12-03',
			repeat: 'monthly',
			paidFromAccountId: 4,
			paid: false,
			splitOn: false
		});
		const long = { ...t, description: 'x'.repeat(100) };
		expect(billOfTransaction(long, today).name).toHaveLength(80);
	});
});

describe('dateWindow', () => {
	it('runs 24 months back and 12 ahead, as the server counts them', () => {
		expect(dateWindow('2026-11-15')).toEqual({ first: '2024-11-15', last: '2027-11-15' });
		expect(dateWindow('2028-02-29')).toEqual({ first: '2026-03-01', last: '2029-03-01' });
	});
});

describe('splitText', () => {
	it('leaves out the name of a group the person is not in', () => {
		const portions = [
			{ personId: 1, bp: 5000 },
			{ personId: 2, bp: 5000 }
		];
		expect(splitText({ groupName: 'Household', portions })).toBe('Household 50/50');
		expect(splitText({ portions })).toBe('50/50');
	});
});
