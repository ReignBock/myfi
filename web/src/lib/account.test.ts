import { describe, expect, it } from 'vitest';
import {
	canEdit,
	canUndo,
	canUnlink,
	detailsFormOf,
	detailGroups,
	detailsToInput,
	dueNote,
	entryInput,
	entryTarget,
	kindTag,
	linkText,
	linkTags,
	owedInput,
	payoffEntry,
	otherSideChoices,
	type OtherAccount,
	emptyListText,
	listStart,
	listItems,
	paidToNote,
	paidAnotherWayHelp,
	parseOwed,
	predictionLabel,
	rowControls,
	interestAction,
	promoAction,
	rowTag,
	sinceQuery,
	dayBefore,
	entryFormOf,
	paidFromChoices,
	rowNote,
	startingBalance,
	unlinkLabel,
	undoLinkHelp,
	needsAction,
	shownDescription
} from './account.ts';

describe('sinceQuery', () => {
	it('adds since when there is one', () => {
		expect(sinceQuery('2026-12-04')).toBe('?since=2026-12-04');
		expect(sinceQuery(null)).toBe('');
	});
});

describe('dueNote', () => {
	it('joins its parts with commas', () => {
		expect(dueNote({ financeDay: '2026-12-10', handled: true }, 'USD')).toBe(
			'Finance day Dec 10, 2026, Paid another way'
		);
		expect(dueNote({ financeDay: '2026-12-10', handled: false }, 'USD')).toBe(
			'Finance day Dec 10, 2026'
		);
		expect(dueNote({ handled: true }, 'USD')).toBe('Paid another way');
		expect(dueNote({ handled: false }, 'USD')).toBe('');
	});

	it('names a planned payment', () => {
		expect(dueNote({ handled: false, plannedCents: 30000 }, 'USD')).toBe('Planned payment $300');
		expect(dueNote({ financeDay: '2026-12-01', handled: false, plannedCents: 30000 }, 'USD')).toBe(
			'Finance day Dec 1, 2026, Planned payment $300'
		);
		expect(dueNote({ handled: false, plannedCents: 30000 }, 'EUR')).toBe('Planned payment 300 EUR');
	});
});

describe('rights', () => {
	it('lets owners and editors edit', () => {
		expect(canEdit('owner')).toBe(true);
		expect(canEdit('edit')).toBe(true);
		expect(canEdit('view')).toBe(false);
	});
});

describe('rowControls', () => {
	it('gives a synced row no control', () => {
		expect(rowControls({ source: 'synced', pending: false }, true)).toEqual({
			edit: false,
			remove: false
		});
		expect(rowControls({ source: 'synced', pending: true }, true)).toEqual({
			edit: false,
			remove: false
		});
	});

	it('lets an editor change and remove a manually added row', () => {
		expect(rowControls({ source: 'manual', pending: false }, true)).toEqual({
			edit: true,
			remove: true
		});
	});

	it('lets an editor change and remove an expected row', () => {
		expect(rowControls({ source: 'expected', pending: false }, true)).toEqual({
			edit: true,
			remove: true
		});
	});

	it("gives a bill's due date no control", () => {
		expect(rowControls({ source: 'expected', pending: false, billDue: true }, true)).toEqual({
			edit: false,
			remove: false
		});
	});

	it('gives view rights no control', () => {
		expect(rowControls({ source: 'manual', pending: false }, false)).toEqual({
			edit: false,
			remove: false
		});
		expect(rowControls({ source: 'expected', pending: false }, false)).toEqual({
			edit: false,
			remove: false
		});
	});
});

describe('rowTag', () => {
	it('marks pending and expected rows', () => {
		expect(rowTag({ source: 'synced', pending: true })).toBe('Pending');
		expect(rowTag({ source: 'expected', pending: false })).toBe('Expected');
		expect(rowTag({ source: 'synced', pending: false })).toBeNull();
		expect(rowTag({ source: 'manual', pending: false })).toBeNull();
	});
	it('marks interest on a savings account', () => {
		expect(rowTag({ source: 'synced', pending: false, interest: true })).toBe('Interest');
		expect(rowTag({ source: 'manual', pending: false, interest: true })).toBe('Interest');
		expect(rowTag({ source: 'synced', pending: false, interest: false })).toBeNull();
	});
});

describe('kindTag', () => {
	it('names each kind; a charge linked to an expected one was Planned', () => {
		expect(kindTag('bill')).toBe('Bill');
		expect(kindTag('split')).toBe('Split');
		expect(kindTag('payment')).toBe('Payment');
		expect(kindTag('transfer')).toBe('Transfer');
		expect(kindTag('expected')).toBe('Planned');
		expect(kindTag('pay')).toBe('Pay');
	});
});

describe('linkTags', () => {
	const match = {
		description: 'Car insurance',
		expectedOn: '2026-12-15',
		expectedCents: -120000,
		differenceCents: -8400,
		repeat: 'none' as const,
		state: 'different' as const,
		automatic: true,
		undoable: true,
		amountOffer: false,
		pay: false,
		bill: false
	};
	it('tags a row by what it is linked to, once per kind, then Automatic', () => {
		expect(
			linkTags({
				links: [
					{ kind: 'payment', automatic: true, targetName: 'Card' },
					{ kind: 'transfer', automatic: false, targetName: 'Card' }
				]
			})
		).toEqual({ kinds: ['payment', 'transfer'], automatic: true });
		expect(linkTags({ links: [{ kind: 'bill', automatic: false }] })).toEqual({
			kinds: ['bill'],
			automatic: false
		});
	});
	it('tags a matched charge Planned, automatic when its match was', () => {
		expect(
			linkTags({
				match,
				links: [{ kind: 'expected', automatic: true, targetName: 'Car insurance' }]
			})
		).toEqual({ kinds: ['expected'], automatic: true });
		expect(linkTags({ match: { ...match, automatic: false }, links: [] })).toEqual({
			kinds: ['expected'],
			automatic: false
		});
	});
	it('tags a matched deposit Pay, once', () => {
		const pay = { ...match, pay: true };
		expect(
			linkTags({ match: pay, links: [{ kind: 'pay', automatic: true, targetName: 'Salary' }] })
		).toEqual({ kinds: ['pay'], automatic: true });
	});
	it('has no tags for a row with no links', () => {
		expect(linkTags({ links: [] })).toEqual({ kinds: [], automatic: false });
	});
});

describe('linkText', () => {
	it('names what the row is linked to', () => {
		expect(linkText({ kind: 'bill', targetName: 'Utility Co', automatic: false })).toBe(
			'Utility Co (bill)'
		);
		expect(linkText({ kind: 'bill', automatic: false })).toBe('Split bill');
		expect(linkText({ kind: 'split', automatic: false })).toBe('A split');
		expect(linkText({ kind: 'payment', targetName: 'Visa', automatic: false })).toBe(
			'Visa (payment)'
		);
		expect(linkText({ kind: 'payment', automatic: false })).toBe('A payment');
		expect(linkText({ kind: 'transfer', targetName: 'Savings', automatic: false })).toBe(
			'Savings (transfer)'
		);
		expect(linkText({ kind: 'transfer', automatic: false })).toBe('A transfer');
		expect(linkText({ kind: 'expected', targetName: 'Water', automatic: true })).toBe(
			'Water (expected)'
		);
	});
});

describe('entryInput', () => {
	it('signs money out negative and money in positive', () => {
		expect(
			entryInput({ description: ' Rent ', amount: '1,200', direction: 'out', date: '2026-12-01' })
		).toEqual({ input: { description: 'Rent', amountCents: -120000, postedOn: '2026-12-01' } });
		expect(
			entryInput({ description: 'Pay', amount: '40.5', direction: 'in', date: '2026-12-01' })
		).toEqual({ input: { description: 'Pay', amountCents: 4050, postedOn: '2026-12-01' } });
	});

	it('names each missing field', () => {
		expect(entryInput({ description: ' ', amount: 'x', direction: 'in', date: '' })).toEqual({
			errors: {
				description: 'Enter a description.',
				amount: 'Enter an amount like 12.50.',
				date: 'Enter a date.'
			}
		});
	});
});

describe('otherSideChoices', () => {
	const make = (id: number, more: Partial<OtherAccount> = {}): OtherAccount => ({
		id,
		shownName: `Account ${id}`,
		kind: 'checking',
		currency: 'USD',
		manual: true,
		hidden: false,
		rights: 'owner',
		...more
	});
	const self = make(1);
	const ids = (list: OtherAccount[], direction: 'in' | 'out') =>
		otherSideChoices(list, self, direction).map((a) => a.id);

	it('offers other manual accounts the person can edit, either way', () => {
		const list = [self, make(2), make(3, { kind: 'card', rights: 'edit' })];
		expect(ids(list, 'out')).toEqual([2, 3]);
		expect(ids(list, 'in')).toEqual([2, 3]);
	});
	it('leaves out another currency, hidden, and view only', () => {
		const list = [
			make(2, { currency: 'EUR' }),
			make(3, { hidden: true }),
			make(4, { rights: 'view' })
		];
		expect(ids(list, 'out')).toEqual([]);
	});
	it('never takes money from a synced debt', () => {
		const list = [
			make(2, { manual: false }),
			make(3, { manual: false, kind: 'card' }),
			make(4, { manual: false, kind: 'loan' })
		];
		expect(ids(list, 'out')).toEqual([2, 3, 4]);
		expect(ids(list, 'in')).toEqual([2]);
	});
});

describe('payoffEntry', () => {
	it('pays all that is owed, as a deposit', () => {
		const pay = { description: 'Payment', amount: '1284.10', direction: 'in' };
		expect(payoffEntry({ kind: 'card', balanceCents: -128410 })).toEqual(pay);
		expect(payoffEntry({ kind: 'loan', balanceCents: -128410 })).toEqual(pay);
		expect(payoffEntry({ kind: 'promotion', balanceCents: -128410 })).toEqual(pay);
	});
	it('offers nothing when nothing is owed, or on a cash account', () => {
		expect(payoffEntry({ kind: 'card', balanceCents: 0 })).toBeNull();
		expect(payoffEntry({ kind: 'card', balanceCents: 1200 })).toBeNull();
		expect(payoffEntry({ kind: 'checking', balanceCents: -4025 })).toBeNull();
	});
});

describe('owed amounts', () => {
	it('reads owed text as a balance with the bank sign', () => {
		expect(parseOwed('4,500')).toEqual({ cents: -450000 });
		expect(parseOwed('0')).toEqual({ cents: 0 });
		expect(parseOwed('$0.00')).toEqual({ cents: 0 });
		expect(parseOwed('abc')).toEqual({ error: 'Enter an amount like 12.50.' });
	});

	it('reads a credit as a positive balance', () => {
		expect(parseOwed('12', true)).toEqual({ cents: 1200 });
		expect(parseOwed('0', true)).toEqual({ cents: 0 });
	});

	it('fills the field with what is owed or the credit', () => {
		expect(owedInput(-811809)).toEqual({ amount: '8118.09', credit: false });
		expect(owedInput(-450000)).toEqual({ amount: '4500.00', credit: false });
		expect(owedInput(0)).toEqual({ amount: '0.00', credit: false });
		expect(owedInput(1200)).toEqual({ amount: '12.00', credit: true });
	});

	it('stores an unchanged field as the same balance', () => {
		for (const b of [-811809, -450000, 0, 1200, 1]) {
			const f = owedInput(b);
			expect(parseOwed(f.amount, f.credit)).toEqual({ cents: b });
		}
	});

	it('labels a prediction as owed or a credit', () => {
		expect(predictionLabel({ balanceCents: -811809 }, 'USD')).toBe('-$8,118.09');
		expect(predictionLabel({ balanceCents: 0 }, 'USD')).toBe('$0');
		expect(predictionLabel({ balanceCents: 1200 }, 'USD')).toBe('$12');
		expect(predictionLabel({ balanceCents: -811809 }, 'EUR')).toBe('-8,118.09 EUR');
	});
});

describe('startingBalance', () => {
	it('stores what is owed with the bank sign', () => {
		expect(startingBalance('card', '500')).toEqual({ cents: -50000 });
		expect(startingBalance('loan', '0')).toEqual({ cents: 0 });
	});

	it('keeps a cash balance positive', () => {
		expect(startingBalance('savings', '250')).toEqual({ cents: 25000 });
		expect(startingBalance('checking', '0')).toEqual({ cents: 0 });
		expect(startingBalance('checking', 'x')).toEqual({ error: 'Enter an amount like 12.50.' });
	});

	it('stores a card in credit as positive', () => {
		expect(startingBalance('card', '12', true)).toEqual({ cents: 1200 });
		expect(startingBalance('promotion', '0', true)).toEqual({ cents: 0 });
	});

	it('stores an overdrawn checking or savings account as negative', () => {
		expect(startingBalance('checking', '40.25', true)).toEqual({ cents: -4025 });
		expect(startingBalance('savings', '0', true)).toEqual({ cents: 0 });
		expect(startingBalance('savings', 'x', true)).toEqual({ error: 'Enter an amount like 12.50.' });
	});
});

describe('details', () => {
	it('builds a card with a fixed minimum', () => {
		const f = { ...detailsFormOf('card'), dueDay: '12', rate: '19.99', minAmount: '35' };
		expect(detailsToInput('card', f)).toEqual({
			details: { dueDay: 12, rateBp: 1999, minPaymentCents: 3500, cardPayment: 'dueDate' }
		});
	});

	it('builds a card with a percentage minimum and floor', () => {
		const f = {
			...detailsFormOf('card'),
			dueDay: '1',
			rate: '20',
			minForm: 'percent' as const,
			minPercent: '2',
			minFloor: '25'
		};
		expect(detailsToInput('card', f)).toEqual({
			details: {
				dueDay: 1,
				rateBp: 2000,
				minPaymentBp: 200,
				minPaymentFloorCents: 2500,
				cardPayment: 'dueDate'
			}
		});
	});

	it('builds a loan with a term or a payoff date', () => {
		const f = {
			...detailsFormOf('loan'),
			loanType: 'auto' as const,
			dueDay: '1',
			rate: '6',
			payment: '200',
			term: '36'
		};
		expect(detailsToInput('loan', f)).toEqual({
			details: { loanType: 'auto', dueDay: 1, rateBp: 600, paymentCents: 20000, termMonths: 36 }
		});
		const g = { ...f, endForm: 'payoff' as const, payoffOn: '2029-12-01' };
		expect(detailsToInput('loan', g)).toEqual({
			details: {
				loanType: 'auto',
				dueDay: 1,
				rateBp: 600,
				paymentCents: 20000,
				payoffOn: '2029-12-01'
			}
		});
	});

	it("asks for a loan's type, and fills it from saved details", () => {
		const f = { ...detailsFormOf('loan'), dueDay: '1', rate: '6', payment: '200', term: '36' };
		expect(detailsToInput('loan', f)).toEqual({ errors: { loanType: "Choose the loan's type." } });
		expect(
			detailsFormOf('loan', { dueDay: 1, rateBp: 600, paymentCents: 20000, loanType: 'mortgage' })
				.loanType
		).toBe('mortgage');
		expect(detailsFormOf('card').loanType).toBe('');
	});

	it("adds a loan's original amount and first payment date when given", () => {
		const f = {
			...detailsFormOf('loan'),
			dueDay: '10',
			rate: '12',
			payment: '150',
			term: '360',
			original: '1200',
			firstPaymentOn: '2026-09-10',
			loanType: 'other' as const
		};
		const d = {
			loanType: 'other' as const,
			dueDay: 10,
			rateBp: 1200,
			paymentCents: 15000,
			termMonths: 360,
			originalCents: 120000,
			firstPaymentOn: '2026-09-10'
		};
		expect(detailsToInput('loan', f)).toEqual({ details: d });
		expect(detailsToInput('loan', { ...f, original: 'x' })).toEqual({
			errors: { original: 'Enter an amount like 12.50.' }
		});
		expect(detailsToInput('loan', detailsFormOf('loan', d))).toEqual({ details: d });
		expect(detailGroups('loan', d, 'USD')[2]).toEqual({
			title: 'Loan',
			rows: [
				{ label: 'Type', value: 'Other' },
				{ label: 'Borrowed', value: '$1,200.00' },
				{ label: 'First payment', value: 'Sep 10, 2026' },
				{ label: 'Term', value: '360 months' }
			]
		});
	});

	it('builds a promotion account at 0%', () => {
		const f = {
			...detailsFormOf('promotion'),
			dueDay: '5',
			payment: '50',
			promoEndOn: '2027-06-01',
			postRate: '29.99'
		};
		expect(detailsToInput('promotion', f)).toEqual({
			details: {
				dueDay: 5,
				rateBp: 0,
				paymentCents: 5000,
				promoEndOn: '2027-06-01',
				postPromoRateBp: 2999,
				payoffDays: 30
			}
		});
	});

	it('starts a new promotion account at 30 days before the end, but keeps saved details as they are', () => {
		expect(detailsFormOf('promotion').payoffDays).toBe('30');
		expect(detailsFormOf('card').payoffDays).toBe('');
		const saved = {
			dueDay: 5,
			rateBp: 0,
			paymentCents: 5000,
			promoEndOn: '2027-06-01',
			postPromoRateBp: 0
		};
		expect(detailsFormOf('promotion', saved).payoffDays).toBe('');
	});

	it("takes a promotion account's $0 payment, but not a loan's", () => {
		const promo = {
			...detailsFormOf('promotion'),
			dueDay: '5',
			payment: '0',
			promoEndOn: '2027-06-01',
			postRate: '29.99'
		};
		expect(detailsToInput('promotion', promo)).toHaveProperty('details.paymentCents', 0);
		const loan = {
			...detailsFormOf('loan'),
			dueDay: '1',
			rate: '6',
			payment: '0',
			term: '36',
			loanType: 'auto' as const
		};
		expect(detailsToInput('loan', loan)).toEqual({
			errors: { payment: 'The amount must be more than 0.' }
		});
	});

	it('names fields that do not parse', () => {
		const f = { ...detailsFormOf('loan'), dueDay: '40', rate: 'x', payment: '', term: '0' };
		expect(detailsToInput('loan', f)).toEqual({
			errors: {
				dueDay: 'Choose a due day from 1 to 31.',
				rate: 'Enter a percentage from 0 to 100, like 33.33.',
				payment: 'Enter an amount like 12.50.',
				loanType: "Choose the loan's type.",
				term: 'Enter a term from 1 to 1200 months.'
			}
		});
	});

	it('round-trips saved details into the form', () => {
		const d = {
			dueDay: 12,
			rateBp: 1999,
			minPaymentBp: 200,
			minPaymentFloorCents: 2500,
			cardPayment: 'financeDay' as const
		};
		const f = detailsFormOf('card', d);
		expect(f.minForm).toBe('percent');
		expect(detailsToInput('card', f)).toEqual({ details: d });
	});

	it('reads saved details as groups of labels and values', () => {
		expect(
			detailGroups('card', { dueDay: 12, rateBp: 1999, minPaymentCents: 3500 }, 'USD')
		).toEqual([
			{
				title: 'Payment',
				rows: [
					{ label: 'Due', value: '12th of each month' },
					{ label: 'Minimum', value: '$35' },
					{ label: 'How you pay it', value: 'In full by the due date' },
					{ label: 'Paid from', value: 'Not set', unset: true }
				]
			},
			{ title: 'Interest', rows: [{ label: 'Rate', value: '19.99%' }] }
		]);
		expect(
			detailGroups(
				'card',
				{
					dueDay: 1,
					rateBp: 0,
					minPaymentBp: 200,
					minPaymentFloorCents: 2500
				},
				'USD'
			)[0]?.rows[1]
		).toEqual({ label: 'Minimum', value: '2% of the balance, at least $25' });
		expect(
			detailGroups(
				'loan',
				{ dueDay: 1, rateBp: 600, paymentCents: 20000, payoffOn: '2030-01-01' },
				'USD'
			)
		).toEqual([
			{
				title: 'Payment',
				rows: [
					{ label: 'Due', value: '1st of each month' },
					{ label: 'Payment', value: '$200' },
					{ label: 'Paid from', value: 'Not set', unset: true }
				]
			},
			{ title: 'Interest', rows: [{ label: 'Rate', value: '6%' }] },
			{
				title: 'Loan',
				rows: [
					{ label: 'Type', value: 'Not set', unset: true },
					{ label: 'Borrowed', value: 'Not set', unset: true },
					{ label: 'First payment', value: 'Not set', unset: true },
					{ label: 'Paid off by', value: 'Jan 1, 2030' }
				]
			}
		]);
		expect(
			detailGroups(
				'promotion',
				{
					dueDay: 23,
					rateBp: 0,
					paymentCents: 5000,
					promoEndOn: '2027-06-01',
					postPromoRateBp: 2999
				},
				'USD'
			)
		).toEqual([
			{
				title: 'Payment',
				rows: [
					{ label: 'Due', value: '23rd of each month' },
					{ label: 'Payment', value: '$50' },
					{ label: 'Paid from', value: 'Not set', unset: true }
				]
			},
			{
				title: 'Promotion',
				rows: [
					{ label: 'Bought', value: 'Not set', unset: true },
					{ label: 'Purchase amount', value: 'Not set', unset: true },
					{ label: 'Ends', value: 'Jun 1, 2027' },
					{ label: 'Rate after', value: '29.99%' }
				]
			},
			{
				title: 'Payoff',
				rows: [{ label: 'Pay off', value: 'By the end date' }]
			}
		]);
	});

	it("reads the amounts of saved details in the account's currency", () => {
		const amounts = (kind: 'card' | 'loan' | 'promotion', d: Parameters<typeof detailGroups>[1]) =>
			detailGroups(kind, d, 'EUR')
				.flatMap((g) => g.rows)
				.filter((r) => r.value.includes('EUR'))
				.map((r) => `${r.label}: ${r.value}`);
		expect(
			amounts('card', {
				dueDay: 1,
				rateBp: 0,
				minPaymentCents: 3500,
				minPaymentBp: 200,
				minPaymentFloorCents: 2500,
				cardPayment: 'amount',
				paymentCents: 10000
			})
		).toEqual([
			'Minimum: 35 EUR',
			'Minimum: 2% of the balance, at least 25 EUR',
			'How you pay it: 100 EUR each month'
		]);
		expect(
			amounts('loan', { dueDay: 1, rateBp: 600, paymentCents: 20000, originalCents: 1000000 })
		).toEqual(['Payment: 200 EUR', 'Borrowed: 10,000.00 EUR']);
		expect(
			amounts('promotion', { dueDay: 1, rateBp: 0, paymentCents: 5000, purchaseCents: 300000 })
		).toEqual(['Payment: 50 EUR', 'Purchase amount: 3,000 EUR']);
	});

	it("takes a promotion account's purchase and payoff days", () => {
		const f = {
			...detailsFormOf('promotion'),
			dueDay: '5',
			payment: '50',
			promoEndOn: '2028-01-15',
			postRate: '26.99',
			purchaseOn: '2025-01-15',
			purchase: '3,000',
			payoffDays: '75'
		};
		const details = {
			dueDay: 5,
			rateBp: 0,
			paymentCents: 5000,
			promoEndOn: '2028-01-15',
			postPromoRateBp: 2699,
			purchaseOn: '2025-01-15',
			purchaseCents: 300000,
			payoffDays: 75
		};
		expect(detailsToInput('promotion', f)).toEqual({ details });
		expect(detailsToInput('promotion', detailsFormOf('promotion', details))).toEqual({ details });
		expect(detailGroups('promotion', details, 'USD').slice(1)).toEqual([
			{
				title: 'Promotion',
				rows: [
					{ label: 'Bought', value: 'Jan 15, 2025' },
					{ label: 'Purchase amount', value: '$3,000' },
					{ label: 'Ends', value: 'Jan 15, 2028' },
					{ label: 'Rate after', value: '26.99%' }
				]
			},
			{
				title: 'Payoff',
				rows: [{ label: 'Pay off', value: '75 days before the end' }]
			}
		]);
	});

	it('names promotion fields that do not parse', () => {
		const f = {
			...detailsFormOf('promotion'),
			dueDay: '5',
			payment: '50',
			promoEndOn: '2028-01-15',
			postRate: '26.99',
			purchase: 'x',
			payoffDays: '2000'
		};
		expect(detailsToInput('promotion', f)).toEqual({
			errors: {
				purchase: 'Enter an amount like 12.50.',
				payoffDays: 'Enter 1 to 1095 days.'
			}
		});
	});
});

describe('canUndo', () => {
	const pay = { kind: 'payment' as const, automatic: true };
	const bill = { kind: 'bill' as const, automatic: true, groupId: 3 };

	it('offers Undo on an automatic link to people who can unlink it', () => {
		expect(canUndo(pay, [pay], true)).toBe(true);
		expect(canUndo(bill, [bill], true)).toBe(true);
		const transfer = { kind: 'transfer' as const, automatic: true };
		expect(canUndo(transfer, [pay, transfer], true)).toBe(true);
	});

	it('never offers it without edit rights, outside the bill group, or on a hand-made link', () => {
		expect(canUndo(pay, [pay], false)).toBe(false);
		const outside = { kind: 'bill' as const, automatic: true };
		expect(canUndo(outside, [outside], true)).toBe(false);
		const manual = { kind: 'payment' as const, automatic: false };
		expect(canUndo(manual, [manual], true)).toBe(false);
	});

	it('offers it only on the link that unlinking removes', () => {
		// Unlinking removes the bill link first, so a payment beside it gets no Undo.
		expect(canUndo(pay, [bill, pay], true)).toBe(false);
		expect(canUndo(bill, [bill, pay], true)).toBe(true);
	});
});

describe('canUnlink', () => {
	const pay = { kind: 'payment' as const, automatic: false };
	const bill = { kind: 'bill' as const, automatic: false, groupId: 3 };

	it('offers Unlink on a hand-made link to people who can remove it', () => {
		expect(canUnlink(pay, [pay], true)).toBe(true);
		expect(canUnlink(bill, [bill], true)).toBe(true);
	});

	it('never offers it on an automatic link: that one gets Undo', () => {
		const auto = { kind: 'payment' as const, automatic: true };
		expect(canUnlink(auto, [auto], true)).toBe(false);
	});

	it('follows the rights and the link that unlinking removes, as Undo does', () => {
		expect(canUnlink(pay, [pay], false)).toBe(false);
		const outside = { kind: 'bill' as const, automatic: false };
		expect(canUnlink(outside, [outside], true)).toBe(false);
		expect(canUnlink(pay, [bill, pay], true)).toBe(false);
	});
});

describe('dayBefore', () => {
	it('gives the day before, across months and years', () => {
		expect(dayBefore('2026-12-14')).toBe('2026-12-13');
		expect(dayBefore('2026-03-01')).toBe('2026-02-28');
		expect(dayBefore('2028-03-01')).toBe('2028-02-29');
		expect(dayBefore('2027-01-01')).toBe('2026-12-31');
	});
});

describe('expected repeats', () => {
	it('sends a repeat only when the form has one', () => {
		const base = { description: 'Car insurance', amount: '1200', direction: 'out' as const };
		expect(entryInput({ ...base, date: '2026-08-02', repeat: 'yearly' })).toEqual({
			input: {
				description: 'Car insurance',
				amountCents: -120000,
				postedOn: '2026-08-02',
				repeat: 'yearly'
			}
		});
		expect(entryInput({ ...base, date: '2026-08-02' })).toEqual({
			input: { description: 'Car insurance', amountCents: -120000, postedOn: '2026-08-02' }
		});
	});

	it('fills the repeat of an expected row only', () => {
		const t = { description: 'Rent', amountCents: -90000, postedOn: '2026-12-01' };
		expect(entryFormOf({ ...t, source: 'expected', repeat: 'monthly' }).repeat).toBe('monthly');
		expect(entryFormOf({ ...t, source: 'manual', repeat: 'none' }).repeat).toBeUndefined();
	});

	it('notes how a row came in, beside its description', () => {
		const t = { pending: false };
		expect(rowNote({ ...t, source: 'synced', repeat: 'none' })).toBe('');
		expect(rowNote({ ...t, source: 'manual', repeat: 'none' })).toBe('Added manually');
		expect(rowNote({ ...t, source: 'synced', pending: true, repeat: 'none' })).toBe(
			'Not posted yet'
		);
		expect(rowNote({ ...t, source: 'expected', repeat: 'none' })).toBe('');
		expect(rowNote({ ...t, source: 'expected', repeat: 'monthly' })).toBe('Every month');
		expect(rowNote({ ...t, source: 'expected', repeat: 'yearly' })).toBe('Every year');
	});
});

describe('paid from', () => {
	const account = (
		id: number,
		kind: 'checking' | 'savings' | 'card',
		rights: 'owner' | 'edit' | 'view',
		more: { hidden?: boolean; currency?: string } = {}
	) => ({
		id,
		kind,
		rights,
		shownName: `Account ${id}`,
		hidden: more.hidden ?? false,
		currency: more.currency ?? 'USD'
	});

	it('offers US dollar checking and savings accounts the person can edit and sees', () => {
		const list = [
			account(1, 'checking', 'owner'),
			account(2, 'savings', 'edit'),
			account(3, 'checking', 'view'),
			account(4, 'card', 'owner'),
			account(5, 'checking', 'owner', { hidden: true }),
			account(6, 'savings', 'owner', { currency: 'CAD' })
		];
		expect(paidFromChoices(list).map((a) => a.id)).toEqual([1, 2]);
	});

	it('round-trips the paying account through the details form', () => {
		const d = {
			dueDay: 12,
			rateBp: 1999,
			minPaymentCents: 3500,
			cardPayment: 'dueDate' as const,
			paidFromAccountId: 7
		};
		const f = detailsFormOf('card', d);
		expect(f.paidFrom).toBe('7');
		expect(detailsToInput('card', f)).toEqual({ details: d });
		expect(detailsToInput('card', { ...f, paidFrom: '' })).toEqual({
			details: { dueDay: 12, rateBp: 1999, minPaymentCents: 3500, cardPayment: 'dueDate' }
		});
	});

	it('names the paying account in the details', () => {
		const d = { dueDay: 12, rateBp: 0, paymentCents: 5000, paidFromAccountId: 7 };
		const names = (id: number) => (id === 7 ? 'Bills checking' : undefined);
		expect(detailGroups('loan', d, 'USD', names)[0]?.rows.at(-1)).toEqual({
			label: 'Paid from',
			value: 'Bills checking'
		});
		expect(detailGroups('loan', d, 'USD')[0]?.rows.at(-1)).toEqual({
			label: 'Paid from',
			value: 'An account not shared with you',
			unset: true
		});
	});
});

describe('promoAction', () => {
	const charge = { id: 5, source: 'synced' as const, pending: false, amountCents: -129999 };
	it('offers the gift on a posted charge of a card the person can edit', () => {
		expect(promoAction(charge, true, new Set())).toBe('mark');
		expect(promoAction({ ...charge, source: 'manual' }, true, new Set())).toBe('mark');
	});
	it('tags a charge that is already a promotion, with or without edit rights', () => {
		expect(promoAction(charge, true, new Set([5]))).toBe('promotion');
		expect(promoAction(charge, false, new Set([5]))).toBe('promotion');
	});
	it('offers nothing on money in, a pending or expected row, or without edit rights', () => {
		expect(promoAction({ ...charge, amountCents: 2500 }, true, new Set())).toBeNull();
		expect(promoAction({ ...charge, pending: true }, true, new Set())).toBeNull();
		expect(promoAction({ ...charge, source: 'expected' }, true, new Set())).toBeNull();
		expect(promoAction(charge, false, new Set())).toBeNull();
	});
	it('offers nothing on a charge that pays another account', () => {
		const paid = { ...charge, links: [{ kind: 'payment' as const, automatic: false }] };
		expect(promoAction(paid, true, new Set())).toBeNull();
		const billed = { ...charge, links: [{ kind: 'bill' as const, automatic: false }] };
		expect(promoAction(billed, true, new Set())).toBe('mark');
	});
});

describe('interestAction', () => {
	const row = { source: 'synced' as const, pending: false, amountCents: 6210, interest: false };
	it('offers Mark as interest on posted money in, with edit rights on a savings account', () => {
		expect(interestAction(row, true, true)).toBe('mark');
		expect(interestAction({ ...row, source: 'manual' }, true, true)).toBe('mark');
	});
	it('offers Not interest on a row counted as interest', () => {
		expect(interestAction({ ...row, interest: true }, true, true)).toBe('unmark');
	});
	it('offers nothing elsewhere', () => {
		expect(interestAction(row, false, true)).toBeNull();
		expect(interestAction(row, true, false)).toBeNull();
		expect(interestAction({ ...row, pending: true }, true, true)).toBeNull();
		expect(interestAction({ ...row, amountCents: -6210 }, true, true)).toBeNull();
		expect(interestAction({ ...row, source: 'expected' }, true, true)).toBeNull();
	});
});

describe('entryTarget', () => {
	const today = '2026-12-17';
	const input = { description: 'Gift', amountCents: -2500, postedOn: today };
	it("adds a manual account's transaction dated today or earlier as a transaction", () => {
		expect(entryTarget({ ...input, repeat: 'none' }, today, true)).toBe('entries');
		expect(entryTarget({ ...input, postedOn: '2026-12-01' }, today, true)).toBe('entries');
	});
	it('adds money out that has not happened as a bill', () => {
		expect(entryTarget({ ...input, postedOn: '2026-12-18', repeat: 'none' }, today, true)).toBe(
			'bills'
		);
		expect(entryTarget({ ...input, repeat: 'monthly' }, today, true)).toBe('bills');
	});
	it('adds money in that has not happened as expected', () => {
		const pay = { ...input, amountCents: 2500 };
		expect(entryTarget({ ...pay, postedOn: '2026-12-18' }, today, true)).toBe('expected');
		expect(entryTarget({ ...pay, repeat: 'monthly' }, today, true)).toBe('expected');
	});
	it('adds none on a synced account as a transaction', () => {
		expect(entryTarget(input, today, false)).toBe('bills');
		expect(entryTarget({ ...input, amountCents: 2500 }, today, false)).toBe('expected');
	});
});

describe('unlinkLabel', () => {
	const match = {
		description: 'Water',
		expectedOn: '2026-12-01',
		expectedCents: -4500,
		differenceCents: -30,
		repeat: 'none' as const,
		automatic: true,
		state: 'paid' as const,
		undoable: true,
		amountOffer: false,
		pay: false,
		bill: false
	};
	const auto = { kind: 'payment' as const, automatic: true };
	const manual = { kind: 'payment' as const, automatic: false };

	it("names the menu item that removes the row's links", () => {
		expect(unlinkLabel({ match, links: [] }, true)).toBe('Undo link');
		expect(unlinkLabel({ links: [auto] }, true)).toBe('Undo link');
		expect(unlinkLabel({ links: [manual] }, true)).toBe('Unlink');
	});

	it('offers nothing without edit rights, links, or an undoable match', () => {
		expect(unlinkLabel({ match, links: [auto] }, false)).toBeNull();
		expect(unlinkLabel({ links: [] }, true)).toBeNull();
		expect(unlinkLabel({ match: { ...match, undoable: false }, links: [] }, true)).toBeNull();
	});
});

describe('paidToNote', () => {
	const pay = (targetName?: string) => ({ kind: 'payment' as const, automatic: false, targetName });
	it('names the account a payment went to', () => {
		expect(paidToNote({ links: [pay('Appliance store 0%')] })).toBe('To Appliance store 0%');
	});
	it('says so when that account is not shared with you', () => {
		expect(paidToNote({ links: [pay()] })).toBe('To an account not shared with you');
	});
	it('is empty without a payment link', () => {
		expect(paidToNote({ links: [] })).toBe('');
		expect(
			paidToNote({ links: [{ kind: 'transfer', automatic: false, targetName: 'Savings' }] })
		).toBe('');
	});
});

describe('listItems', () => {
	const tx = (id: number, postedOn: string) => ({ id, postedOn });
	const pay = (postedOn: string, inBalance = true) => ({
		postedOn,
		amountCents: 4500,
		description: 'STORE CARD ONLINE',
		accountName: 'Everyday',
		automatic: false,
		inBalance
	});
	const rows = [tx(3, '2026-11-20'), tx(2, '2026-11-10'), tx(1, '2026-11-01')];

	it('puts each linked payment among the rows by date, newest first, after rows of its day', () => {
		const items = listItems(rows, [pay('2026-11-12'), pay('2026-11-10')], false, null);
		expect(items.map((i) => ('t' in i ? `t${i.t.id}` : `p${i.p.postedOn}`))).toEqual([
			't3',
			'p2026-11-12',
			't2',
			'p2026-11-10',
			't1'
		]);
	});

	it('leaves out payments not in the balance, before since, or past the rows loaded so far', () => {
		expect(listItems(rows, [pay('2026-11-12', false)], false, null)).toHaveLength(3);
		expect(listItems(rows, [pay('2026-10-01')], false, '2026-11-01')).toHaveLength(3);
		// More rows are still to load: an older payment waits for them.
		expect(listItems(rows, [pay('2026-10-01')], true, null)).toHaveLength(3);
		expect(listItems(rows, [pay('2026-12-01')], false, null, '2026-11-30')).toHaveLength(3);
		expect(listItems(rows, [pay('2026-10-01')], false, null)).toHaveLength(4);
	});

	it('lists payments on an account with no rows of its own', () => {
		expect(listItems([], [pay('2026-11-12')], false, null)).toEqual([{ p: pay('2026-11-12') }]);
	});
});

describe('listStart', () => {
	const manual = { startingBalanceCents: -48219, startingOn: '2026-11-01' };
	const synced = { earlierBalanceCents: -120000, earlierOn: '2026-03-02' };

	it("ends a manual account's list with the balance it was added with", () => {
		expect(listStart(manual, null, false)).toEqual({
			label: 'Account added to myFi',
			on: '2026-11-01',
			cents: -48219
		});
		expect(listStart(manual, '2026-11-01', false)?.label).toBe('Account added to myFi');
	});

	it("ends a synced account's list with the balance before its transactions", () => {
		expect(listStart(synced, null, false)).toEqual({
			label: 'Balance before these',
			on: '2026-03-02',
			cents: -120000
		});
	});

	it('waits for the last page, and hides it before the since day', () => {
		expect(listStart(manual, null, true)).toBeNull();
		expect(listStart(manual, '2026-11-02', false)).toBeNull();
		expect(listStart(synced, '2026-03-03', false)).toBeNull();
		expect(listStart(manual, '2026-10-01', false, '2026-10-31')).toBeNull();
	});

	it('has nothing to show when the transactions make the whole balance', () => {
		expect(listStart({}, null, false)).toBeNull();
	});
});

describe('emptyListText', () => {
	it('says what an empty list means', () => {
		expect(emptyListText(true, null)).toBe('No transactions yet.');
		expect(emptyListText(false, null)).toBe('The bank has sent no transactions for this account.');
		expect(emptyListText(false, '2026-11-01')).toBe('No transactions since then.');
		expect(emptyListText(true, '2026-11-01')).toBe('No transactions since then.');
		expect(emptyListText(true, '2026-11-01', '2026-11-30')).toBe('No transactions on these dates.');
	});
});

describe('paidAnotherWayHelp', () => {
	const text = (parts: { text: string }[]) => parts.map((p) => p.text).join('');

	it('says when to use it on an expected transaction, and what it does', () => {
		expect(text(paidAnotherWayHelp('expected'))).toBe(
			'Use this when you paid it without a charge myFi can link: cash, or an account myFi does not track. A repeating one moves to its next date. A one-off one is removed.'
		);
	});

	it('says an amount due stops showing as overdue', () => {
		expect(text(paidAnotherWayHelp('due'))).toBe(
			'Use this when you paid it without a payment myFi can link: cash, or an account myFi does not track. It no longer shows as overdue.'
		);
	});

	it('says a payoff pays the promotion off', () => {
		expect(text(paidAnotherWayHelp('payoff'))).toBe(
			'Use this when you paid it without a payment myFi can link: cash, or an account myFi does not track. The promotion counts as paid off.'
		);
	});
});

describe('undoLinkHelp', () => {
	const match = {
		description: 'Car insurance',
		expectedOn: '2026-12-15',
		expectedCents: -120000,
		differenceCents: -8400,
		repeat: 'yearly' as const,
		automatic: true,
		state: 'different' as const,
		undoable: true,
		amountOffer: false,
		pay: false,
		bill: false
	};
	const text = (parts: { text: string; value?: boolean }[] | null) =>
		parts?.map((p) => (p.value ? `[${p.text}]` : p.text)).join('');

	it('says what undoing a match does, with its names marked', () => {
		expect(text(undoLinkHelp({ description: 'STATE AUTO INS', match, links: [] }, true))).toBe(
			'Removes the link between [STATE AUTO INS] and the expected transaction [Car insurance].'
		);
	});

	it('names the bill a transaction pays', () => {
		const bill = { ...match, bill: true };
		expect(
			text(undoLinkHelp({ description: 'STATE AUTO INS', match: bill, links: [] }, true))
		).toBe('Removes the link between [STATE AUTO INS] and the bill [Car insurance].');
		expect(linkTags({ match: bill, links: [] }).kinds).toEqual(['bill']);
	});

	it('names the pay a deposit is linked to', () => {
		const pay = { ...match, description: 'Salary', pay: true };
		expect(text(undoLinkHelp({ description: 'PAYROLL', match: pay, links: [] }, true))).toBe(
			'Removes the link between [PAYROLL] and the pay [Salary].'
		);
	});

	it('says what undoing an automatic link does', () => {
		const auto = { kind: 'payment' as const, automatic: true, targetName: 'Rewards Card' };
		expect(text(undoLinkHelp({ description: 'REWARDS CARD PAYMENT', links: [auto] }, true))).toBe(
			'Removes the link between [REWARDS CARD PAYMENT] and [Rewards Card (payment)]. ' +
				'It goes back to Suggestions, and myFi does not link it automatically again.'
		);
	});

	it('has nothing to say where the menu has no Undo link', () => {
		const manual = { kind: 'payment' as const, automatic: false };
		expect(undoLinkHelp({ description: 'X', links: [manual] }, true)).toBeNull();
		expect(undoLinkHelp({ description: 'X', match, links: [] }, false)).toBeNull();
	});
});

describe('shownDescription', () => {
	const match = {
		description: 'Car insurance',
		expectedOn: '2026-12-15',
		expectedCents: -120000,
		differenceCents: -8400,
		repeat: 'yearly' as const,
		automatic: true,
		state: 'different' as const,
		undoable: true,
		amountOffer: false,
		pay: false,
		bill: false
	};

	it('names a matched charge by its expected transaction', () => {
		expect(shownDescription({ description: 'STATE AUTO INS', match })).toBe('Car insurance');
	});

	it('names any other row by its own description', () => {
		expect(shownDescription({ description: 'CITY UTILITIES' })).toBe('CITY UTILITIES');
	});
});

describe('needsAction', () => {
	const match = (state: 'paid' | 'different' | 'offer' | 'done') => ({
		description: 'Car insurance',
		expectedOn: '2026-12-15',
		expectedCents: -120000,
		differenceCents: -8400,
		repeat: 'yearly' as const,
		automatic: true,
		state,
		undoable: true,
		amountOffer: false,
		pay: false,
		bill: false
	});

	it('marks a row with a waiting suggestion, Got it, or the amount question', () => {
		expect(needsAction({}, true, true)).toBe(true);
		expect(needsAction({ match: match('different') }, false, true)).toBe(true);
		expect(needsAction({ match: match('offer') }, false, true)).toBe(true);
	});

	it('leaves a row with nothing to answer unmarked', () => {
		expect(needsAction({}, false, true)).toBe(false);
		expect(needsAction({ match: match('paid') }, false, true)).toBe(false);
		expect(needsAction({ match: match('done') }, false, true)).toBe(false);
	});

	it('marks nothing for someone who cannot edit the account', () => {
		expect(needsAction({ match: match('different') }, true, false)).toBe(false);
	});
});

describe('how a card is paid', () => {
	const card = { dueDay: 12, rateBp: 1999, minPaymentCents: 3500 };
	const paid = (d: object) =>
		detailGroups('card', { ...card, ...d }, 'USD')[0]!.rows.find(
			(r) => r.label === 'How you pay it'
		)?.value;
	it('reads as the full balance by the due date until it is set', () => {
		expect(paid({})).toBe('In full by the due date');
		expect(detailsFormOf('card', card).cardPayment).toBe('dueDate');
	});
	it('names the other choices', () => {
		expect(paid({ cardPayment: 'financeDay' })).toBe('In full every finance day');
		expect(paid({ cardPayment: 'amount', paymentCents: 20000 })).toBe('$200 each month');
	});
	it('sends an amount only with a set amount, and asks for it', () => {
		const f = { ...detailsFormOf('card', card), payment: '200' };
		expect(detailsToInput('card', f)).toEqual({ details: { ...card, cardPayment: 'dueDate' } });
		expect(detailsToInput('card', { ...f, cardPayment: 'amount' })).toEqual({
			details: { ...card, cardPayment: 'amount', paymentCents: 20000 }
		});
		expect(detailsToInput('card', { ...f, cardPayment: 'amount', payment: '' })).toHaveProperty(
			'errors.payment'
		);
	});
});
