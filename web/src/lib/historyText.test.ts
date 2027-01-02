import { describe, expect, it } from 'vitest';
import {
	historyLinks,
	byDay,
	historyRow,
	historyRows,
	withSource,
	type HistoryEntry,
	type HistoryNames,
	type HistoryRow
} from './historyText';

const jordan = { id: 1, name: 'Jordan' };
const casey = { id: 2, name: 'Casey' };
const names: HistoryNames = {
	people: new Map([
		[1, 'Jordan'],
		[2, 'Casey'],
		[3, 'Riley']
	]),
	types: new Map([
		[10, 'Utilities'],
		[11, 'Household']
	]),
	// The reader sees these; account 9 is someone else's.
	accounts: new Map([
		[20, 'Everyday'],
		[21, 'Savings']
	]),
	selfId: 1
};
const home = { id: 5, name: 'Home' };
const everyday = { id: 20, shownName: 'Everyday', kind: 'checking', currency: 'USD' } as const;

/** An entry whose records are in US dollars, unless they say another currency. */
function entry(over: Partial<HistoryEntry>): HistoryEntry {
	const inDollars = (r: HistoryEntry['after']) =>
		r && typeof r === 'object' && !Array.isArray(r) ? { currency: 'USD', ...r } : r;
	return {
		source: 'group',
		id: 1,
		at: '2026-12-12T14:05:00Z',
		viaAi: false,
		actor: casey,
		action: 'bill.created',
		group: home,
		...over,
		before: inDollars(over.before),
		after: inDollars(over.after)
	};
}

/** A line in one string: "Changed Electric (Bill): Amount $180 > $212". */
function say(r: HistoryRow): string {
	const changes = r.changes.map((c) => {
		if (c.from === null && c.to === null) return `${c.field} changed`;
		return r.values ? `${c.field} = ${c.to}` : `${c.field} ${c.from ?? '-'} > ${c.to ?? '-'}`;
	});
	const head = `${r.action} ${r.what}${r.kind ? ` (${r.kind})` : ''}`;
	return changes.length > 0 ? `${head}: ${changes.join('; ')}` : head;
}

type Rec = Record<string, unknown>;
type Case = [action: string, before: Rec | undefined, after: Rec | undefined, said: string];

const generic = 'Changed Other details';

const electric = {
	id: 7,
	billTypeId: 10,
	payee: 'Electric',
	payerId: 1,
	date: '2026-11-05',
	month: '2026-11',
	expectedCents: null,
	actualCents: 18000,
	comment: '',
	recurringBillId: null,
	portions: [
		{ personId: 1, bp: 5000 },
		{ personId: 2, bp: 5000 }
	]
};
const electricValues =
	'Amount = $180; Type = Utilities; Paid by = Jordan; Date = Nov 5, 2026; Month = November 2026; Split = Jordan 50%, Casey 50%';
const split = [
	{ personId: 1, bp: 6000 },
	{ personId: 2, bp: 4000 }
];
const pets = { id: 12, name: 'Pets', portions: split, archived: false };
const mortgage = {
	id: 4,
	billTypeId: 10,
	payee: 'Mortgage',
	payerId: 1,
	expectedCents: 150000,
	dayOfMonth: 1,
	startMonth: '2026-12',
	stopped: false
};

describe('historyRow for a group', () => {
	const group = (action: string, before?: Rec, after?: Rec) =>
		say(historyRow(entry({ action, before, after, month: '2026-11' }), names));

	it.each<Case>([
		['bill.created', undefined, electric, `Added Electric (Bill): ${electricValues}`],
		['bill.paid', undefined, electric, `Paid Electric (Bill): ${electricValues}`],
		['bill.deleted', electric, undefined, `Removed Electric (Bill): ${electricValues}`],
		[
			'bill.updated',
			electric,
			{ ...electric, actualCents: 21200 },
			'Changed Electric (Bill): Amount $180 > $212'
		],
		[
			'bill.updated',
			electric,
			{
				...electric,
				actualCents: 21200,
				expectedCents: 18000,
				payee: 'Power Co',
				billTypeId: 11,
				payerId: 2,
				date: '2026-12-01',
				month: '2026-12',
				comment: 'Rate went up',
				portions: split
			},
			'Changed Power Co (Bill): Amount $180 > $212; Expected amount - > $180; Payee Electric > Power Co; Type Utilities > Household; Paid by Jordan > Casey; Date Nov 5, 2026 > Dec 1, 2026; Month November 2026 > December 2026; Comment - > Rate went up; Split Jordan 50%, Casey 50% > Jordan 60%, Casey 40%'
		],
		[
			'bill.updated',
			{ ...electric, comment: 'Late' },
			{ ...electric, actualCents: null },
			'Changed Electric (Bill): Amount $180 > -; Comment Late > -'
		],
		[
			'bill.updated',
			electric,
			{ ...electric, portions: [...electric.portions].reverse(), recurringBillId: 3 },
			'Changed Electric (Bill)'
		],
		[
			'bill.updated',
			electric,
			{ ...electric, color: 'blue' },
			'Changed Electric (Bill): Other details changed'
		],
		[
			'bill.updated',
			electric,
			{ ...electric, payerId: 42 },
			'Changed Electric (Bill): Paid by Jordan > Someone'
		],
		// Every digit of an amount above 2^31 cents stays.
		[
			'bill.updated',
			electric,
			{ ...electric, actualCents: 99_999_999_999 },
			'Changed Electric (Bill): Amount $180 > $999,999,999.99'
		],
		[
			'month.settled',
			undefined,
			{ transfers: [{ fromPersonId: 1, toPersonId: 2, cents: 239400 }] },
			'Settled November 2026: Jordan paid Casey = $2,394'
		],
		['month.settled', undefined, { transfers: [] }, 'Settled November 2026: Transfers = None'],
		['month.reopened', {}, undefined, 'Reopened November 2026'],
		['group.created', undefined, { name: 'Home' }, 'Added Home (Group)'],
		[
			'group.renamed',
			{ name: 'House' },
			{ name: 'Home' },
			'Changed Home (Group): Name House > Home'
		],
		['member.added', undefined, { personId: 3, name: 'Riley' }, 'Added Riley (Group member)'],
		['member.removed', { personId: 3, name: 'Riley' }, undefined, 'Removed Riley (Group member)'],
		[
			'billtype.created',
			undefined,
			pets,
			'Added Pets (Bill type): Default split = Jordan 60%, Casey 40%'
		],
		[
			'billtype.updated',
			pets,
			{ ...pets, name: 'Animals', portions: electric.portions },
			'Changed Animals (Bill type): Name Pets > Animals; Default split Jordan 60%, Casey 40% > Jordan 50%, Casey 50%'
		],
		['billtype.archived', pets, { ...pets, archived: true }, 'Removed Pets (Bill type)'],
		[
			'recurring.created',
			undefined,
			mortgage,
			'Added Mortgage (Bill): Expected amount = $1,500; Paid by = Jordan; Day of the month = 1; Starts = December 2026'
		],
		[
			'recurring.updated',
			mortgage,
			{ ...mortgage, expectedCents: 152550, payerId: 2 },
			'Changed Mortgage (Bill): Expected amount $1,500 > $1,525.50; Paid by Jordan > Casey'
		],
		[
			'recurring.stopped',
			mortgage,
			{ ...mortgage, stopped: true },
			'Changed Mortgage (Bill): Repeats Every month > Stopped'
		],
		[
			'autoconfirm.set',
			{ on: false, payee: 'Mortgage' },
			{ on: true, payee: 'Mortgage' },
			'Changed Mortgage (Bill): Auto-confirm Off > On'
		],
		// Anything unexpected reads as a generic change.
		['bill.archived', undefined, electric, generic],
		['bill.created', undefined, undefined, generic],
		['bill.updated', { payee: 5, portions: 'none' }, { payee: 6, portions: [null] }, generic],
		['group.renamed', undefined, undefined, generic],
		['recurring.created', undefined, { payee: 7 }, generic]
	])('%s: %j to %j', (action, before, after, said) => {
		expect(group(action, before, after)).toBe(said);
	});

	it('shows an expected amount only until the actual one is known', () => {
		const r = { ...electric, actualCents: null, expectedCents: 5000 };
		expect(group('bill.created', undefined, r)).toContain(': Expected amount = $50;');
		expect(group('bill.created', undefined, { ...r, actualCents: 6000 })).not.toContain('Expected');
	});

	it('says a type changed when its name is unknown', () => {
		const after = { ...electric, billTypeId: 11 };
		const r = historyRow(entry({ action: 'bill.updated', before: electric, after }), {
			people: names.people
		});
		expect(r.changes).toEqual([{ field: 'Type', from: null, to: null }]);
	});
});

describe('historyRow for an account', () => {
	const account = (
		action: string,
		before?: Rec,
		after?: Rec,
		kind: 'checking' | 'savings' | 'card' = 'checking'
	) =>
		say(
			historyRow(
				entry({ source: 'account', account: { ...everyday, kind }, action, before, after }),
				names
			)
		);
	const lunch = {
		id: 4,
		source: 'manual',
		postedOn: '2026-11-05',
		amountCents: -1250,
		description: 'Lunch'
	};
	const insurance = {
		id: 9,
		source: 'expected',
		postedOn: '2026-08-02',
		amountCents: -120000,
		description: 'Car insurance',
		repeat: 'yearly'
	};
	const mark = {
		transactionId: 12,
		postedOn: '2026-11-03',
		amountCents: 50000,
		description: 'From checking'
	};

	it.each<Case>([
		[
			'account.created',
			undefined,
			{ name: 'Cash', kind: 'checking', startingBalanceCents: 128410, startingOn: '2026-11-30' },
			'Added Cash (Account): Kind = Checking; Balance on Nov 30, 2026 = $1,284.10'
		],
		[
			'account.created',
			undefined,
			{ name: 'Everyday', kind: 'checking', bankName: 'Example Bank' },
			'Added Everyday (Account): Bank = Example Bank; Kind = Checking'
		],
		[
			'account.renamed',
			{ displayName: null },
			{ displayName: 'Bills' },
			'Changed Name: Name - > Bills'
		],
		[
			'account.loginlink',
			{ loginLink: null },
			{ loginLink: 'https://bank.example/login' },
			'Changed Login page: Login page - > https://bank.example/login'
		],
		[
			'account.kind',
			{ kind: 'checking' },
			{ kind: 'card' },
			'Changed Kind: Kind Checking > Credit card'
		],
		['account.kind', { kind: 'card' }, { kind: 'card' }, 'Confirmed Kind: Kind = Credit card'],
		[
			'account.kind',
			{ kind: 'savings', savingsRates: [{ fromOn: '2026-09-01', rateBp: 410 }] },
			{ kind: 'checking' },
			'Changed Kind: Kind Savings > Checking; Details of the old kind - > Removed'
		],
		['account.hidden', undefined, { hidden: true }, 'Changed Account: Account Shown > Hidden'],
		['account.hidden', undefined, { hidden: false }, 'Changed Account: Account Hidden > Shown'],
		[
			'share.set',
			undefined,
			{ personId: 2, rights: 'view' },
			'Shared Casey (Sharing): Rights = View'
		],
		[
			'share.set',
			{ personId: 2, rights: 'view' },
			{ personId: 2, rights: 'edit' },
			'Changed Casey (Sharing): Rights View > Edit'
		],
		[
			'share.removed',
			{ personId: 9, rights: 'edit' },
			undefined,
			'Removed Someone (Sharing): Rights = Edit'
		],
		[
			'details.set',
			{ dueDay: 10, rateBp: 2499, minPaymentCents: 2500 },
			{ dueDay: 12, rateBp: 2499, minPaymentCents: 3500 },
			'Changed Details: Due day 10 > 12; Minimum payment $25 > $35'
		],
		[
			'details.set',
			undefined,
			{ dueDay: 1, rateBp: 600 },
			'Added Details: Due day = 1; Interest rate = 6%'
		],
		// A paying account is named when the reader can see it.
		[
			'details.set',
			{ dueDay: 1 },
			{ dueDay: 1, paidFromAccountId: 20 },
			'Changed Details: Paid from - > Everyday'
		],
		[
			'details.set',
			{ dueDay: 1, paidFromAccountId: 20 },
			{ dueDay: 1, paidFromHidden: true },
			'Changed Details: Paid from Everyday > another account'
		],
		[
			'details.set',
			{ dueDay: 1, paidFromHidden: true },
			{ dueDay: 1, paidFromHidden: true },
			'Changed Details: Paid from changed'
		],
		// A payoff account is named when the reader can see it.
		[
			'promotion.payoffaccount',
			{ payoffAccountId: null },
			{ payoffAccountId: 21 },
			'Changed Payoff account: Payoff account - > Savings'
		],
		[
			'promotion.payoffaccount',
			{ id: 4, name: "Casey's laptop", payoffAccountId: 21 },
			{ id: 4, name: "Casey's laptop", payoffAccountHidden: true },
			"Changed Casey's laptop (0% promotion): Payoff account Savings > another account"
		],
		[
			'promotion.payoffaccount',
			{ payoffAccountHidden: true },
			{ payoffAccountHidden: true },
			'Changed Payoff account: Payoff account changed'
		],
		[
			'deposit.set',
			undefined,
			{ amountCents: 20000, fromAccountId: 20, personId: 1 },
			'Added Savings deposit: Amount = $200; From account = Everyday; On the finance days of = Jordan'
		],
		[
			'deposit.set',
			{ amountCents: 20000, fromAccountId: 20, personId: 1 },
			{ amountCents: 23500, fromAccountHidden: true, personId: 2 },
			'Changed Savings deposit: Amount $200 > $235; From account Everyday > another account; On the finance days of Jordan > Casey'
		],
		[
			'deposit.set',
			{ amountCents: 20000, fromAccountHidden: true, personId: 1 },
			{ amountCents: 20000, fromAccountHidden: true, personId: 1 },
			'Changed Savings deposit: From account changed'
		],
		[
			'deposit.removed',
			{ amountCents: 20000, fromAccountHidden: true, personId: 1 },
			undefined,
			'Removed Savings deposit: Amount = $200; From account = another account; On the finance days of = Jordan'
		],
		[
			'promotion.added',
			undefined,
			{ name: 'Sofa', endOn: '2027-10-01', paymentCents: 5000, balanceCents: -60000 },
			'Added Sofa (0% promotion): Balance = -$600; Ends = Oct 1, 2027; Payment = $50'
		],
		[
			'promotion.changed',
			{ id: 3, name: 'Sofa', payoffDays: 7 },
			{ id: 3, name: 'Sofa', payoffDays: 14 },
			'Changed Sofa (0% promotion): Days to pay off before the end 7 > 14'
		],
		[
			'escrow.set',
			undefined,
			{ fromOn: '2026-12-01', amountCents: 40000 },
			'Added Escrow (From Dec 1, 2026): Escrow = $400'
		],
		[
			'escrow.set',
			{ fromOn: '2026-12-01', amountCents: 40000 },
			{ fromOn: '2026-12-01', amountCents: 45000 },
			'Changed Escrow (From Dec 1, 2026): Escrow $400 > $450'
		],
		[
			'planned.set',
			undefined,
			{ dueOn: '2026-12-10', amountCents: 20000 },
			'Added Planned payment (Due Dec 10, 2026): Planned payment = $200'
		],
		[
			'planned.removed',
			{ dueOn: '2026-12-10', amountCents: 20000 },
			undefined,
			'Removed Planned payment (Due Dec 10, 2026): Planned payment = $200'
		],
		[
			'due.handled',
			undefined,
			{ dueOn: '2026-11-10' },
			'Paid Payment due Nov 10, 2026 (Paid another way)'
		],
		[
			'due.handled',
			undefined,
			{ dueOn: '2026-11-10', payoff: true, promotionId: 3 },
			'Paid Payoff due Nov 10, 2026 (Paid another way)'
		],
		[
			'due.unhandled',
			{ dueOn: '2026-11-10' },
			undefined,
			'Changed Payment due Nov 10, 2026: Paid another way Yes > No'
		],
		[
			'due.unhandled',
			{ dueOn: '2026-11-10', payoff: true, promotionId: 3 },
			undefined,
			'Changed Payoff due Nov 10, 2026: Paid another way Yes > No'
		],
		[
			'balance.confirmed',
			undefined,
			{ onDay: '2026-12-10', balanceCents: 50000 },
			'Confirmed Balance (On Dec 10, 2026): Balance = $500'
		],
		[
			'transaction.added',
			undefined,
			lunch,
			'Added Lunch (Transaction): Amount = -$12.50; Date = Nov 5, 2026'
		],
		[
			'transaction.added',
			undefined,
			insurance,
			'Added Car insurance (Expected transaction): Amount = -$1,200; Date = Aug 2, 2026; Repeat = Every year'
		],
		[
			'transaction.changed',
			insurance,
			{ ...insurance, amountCents: -1500, repeat: undefined },
			'Changed Car insurance (Expected transaction): Amount -$1,200 > -$15; Repeat Every year > -'
		],
		[
			'transaction.removed',
			lunch,
			undefined,
			'Removed Lunch (Transaction): Amount = -$12.50; Date = Nov 5, 2026'
		],
		[
			'expected.matched',
			insurance,
			{ transactionId: 4, nextOn: '2027-08-02' },
			'Linked Car insurance (Expected transaction): Next date = Aug 2, 2027'
		],
		[
			'expected.handled',
			insurance,
			undefined,
			'Paid Car insurance (Expected transaction, paid another way)'
		],
		[
			'pay.matched',
			{ name: 'Salary', payOn: '2026-12-20', amountCents: 250000 },
			{ transactionId: 4 },
			'Linked Salary (Pay of Dec 20, 2026)'
		],
		['match.acknowledged', undefined, { transactionId: 4 }, 'Confirmed Different amount (Link)'],
		[
			'match.amount',
			{ amountCents: -120000 },
			{ answer: 'changed', amountCents: -128400 },
			'Changed Expected amount: Expected amount -$1,200 > -$1,284'
		],
		[
			'match.amount',
			{ amountCents: -120000 },
			{ answer: 'kept', amountCents: -120000 },
			'Confirmed Expected amount: Expected amount = -$1,200'
		],
		['match.amount', {}, { answer: 'changed' }, 'Changed Expected amount'],
		['match.amount', {}, { answer: 'kept' }, 'Confirmed Expected amount'],
		['autoconfirm.set', undefined, { on: true }, 'Changed Auto-confirm: Auto-confirm Off > On'],
		['comment.added', undefined, { description: 'Electric' }, 'Commented Electric (Transaction)'],
		[
			'suggestion.rejected',
			undefined,
			{ description: 'Electric' },
			'Rejected Electric (Suggested link)'
		],
		['link', undefined, { kind: 'payment', automatic: true }, 'Linked Payment (Automatic)'],
		['unlink', { kind: 'transfer', automatic: false }, undefined, 'Unlinked Transfer'],
		[
			'link',
			undefined,
			{
				kind: 'payment',
				automatic: true,
				description: 'CARD PMT',
				amountCents: -5000,
				targetAccountId: 21
			},
			'Linked CARD PMT (Payment of $50, Automatic): Pays = Savings'
		],
		[
			'link',
			undefined,
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			'Linked VISA (Payment of 50 EUR): Amount that arrived = $54'
		],
		[
			'payment.changed',
			{
				description: 'VISA',
				targetAccountId: 21,
				amountCents: -5000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			{ description: 'VISA', targetAccountId: 21, amountCents: -6000, currency: 'EUR' },
			'Changed VISA (Payment to Savings): Amount 50 EUR > 60 EUR; Amount that arrived $54 > -'
		],
		[
			'payment.changed',
			{
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			{
				description: 'VISA',
				amountCents: -5500,
				currency: 'USD',
				arrivedCents: 5500,
				arrivedCurrency: 'USD'
			},
			'Changed VISA (Payment): Amount $50 > $55'
		],
		[
			'payment.changed',
			{
				kind: 'transfer',
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'transfer',
				description: 'VISA',
				amountCents: -5500,
				currency: 'USD',
				arrivedCents: 0,
				arrivedCurrency: 'USD'
			},
			'Changed VISA (Transfer): Amount $50 > $55; Amount that arrived $50 > $0'
		],
		[
			'payment.changed',
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: 5000,
				currency: 'USD'
			},
			'Changed VISA (Payment): Amount $50 > $50 came back'
		],
		[
			'payment.changed',
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: 0,
				currency: 'USD'
			},
			'Changed VISA (Payment): Amount $50 > $0'
		],
		[
			'payment.changed',
			{
				kind: 'transfer',
				description: 'VISA',
				amountCents: -5000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'transfer',
				description: 'VISA',
				amountCents: 5000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			'Changed VISA (Transfer): Amount 50 EUR > 50 EUR came back'
		],
		[
			'payment.changed',
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			'Changed VISA (Payment): Amount 50 EUR > $50; Amount that arrived $54 > $50'
		],
		[
			'payment.changed',
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'EUR'
			},
			'Changed VISA (Payment): Amount $50 > 50 EUR; Amount that arrived $50 > -'
		],
		[
			'payment.changed',
			{ targetAccountId: 21, arrivedCents: 5000, arrivedCurrency: 'USD' },
			{ targetAccountId: 21, arrivedCents: 5500, arrivedCurrency: 'USD' },
			'Changed Payment (Savings): Amount that arrived $50 > $55'
		],
		[
			'payment.changed',
			{
				kind: 'payment',
				description: 'VISA',
				amountCents: -5000,
				currency: 'USD',
				arrivedCents: 5000,
				arrivedCurrency: 'USD'
			},
			{ kind: 'payment', description: 'VISA', amountCents: -5000, currency: 'USD' },
			'Changed VISA (Payment): Amount that arrived $50 > -'
		],
		[
			'payment.changed',
			{
				kind: 'transfer',
				description: 'TO THE JAR',
				amountCents: -5000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			{
				kind: 'transfer',
				description: 'TO THE JAR',
				amountCents: -6000,
				currency: 'EUR',
				arrivedCents: 5400,
				arrivedCurrency: 'USD'
			},
			'Changed TO THE JAR (Transfer): Amount 50 EUR > 60 EUR'
		],
		[
			'payment.changed',
			{ kind: 'transfer', arrivedCents: 5000, arrivedCurrency: 'EUR' },
			{ kind: 'transfer', arrivedCents: 6000, arrivedCurrency: 'EUR' },
			'Changed Transfer: Amount that arrived 50 EUR > 60 EUR'
		],
		[
			'link',
			undefined,
			{ kind: 'bill', description: 'POWER CO', amountCents: -18000, payee: 'Electric' },
			'Linked POWER CO (Bill payment of $180): Bill = Electric'
		],
		[
			'details.set',
			{ dueDay: 1 },
			{ dueDay: 1, cardPayment: 'finance_day' },
			'Changed Details: How you pay it In full by the due date > In full every finance day'
		],
		[
			'rate.set',
			undefined,
			{ fromOn: '2026-09-01', rateBp: 410 },
			'Added Savings rate (From Sep 1, 2026): Savings rate = 4.10%'
		],
		[
			'rate.set',
			{ fromOn: '2026-09-01', rateBp: 435 },
			{ fromOn: '2026-09-01', rateBp: 410 },
			'Changed Savings rate (From Sep 1, 2026): Savings rate 4.35% > 4.10%'
		],
		[
			'rate.removed',
			{ fromOn: '2026-09-01', rateBp: 410 },
			undefined,
			'Removed Savings rate (From Sep 1, 2026): Savings rate = 4.10%'
		],
		[
			'interest.picked',
			{ description: 'INT EARNED' },
			{ description: 'INTEREST PAID' },
			'Changed Interest payment: Interest payment INT EARNED > INTEREST PAID'
		],
		[
			'interest.cleared',
			{ description: 'INTEREST PAID' },
			undefined,
			'Removed Interest payment: Interest payment = INTEREST PAID'
		],
		[
			'interest.marked',
			undefined,
			{ ...mark, interest: false },
			'Changed From checking ($500.00 on Nov 3, 2026): Counts as interest - > No'
		],
		[
			'interest.unmarked',
			{ ...mark, interest: true },
			undefined,
			'Changed From checking ($500.00 on Nov 3, 2026): Counts as interest Yes > -'
		],
		// Anything unexpected reads as a generic change.
		['something.new', undefined, undefined, generic],
		['account.renamed', undefined, 'nonsense' as never, generic],
		['link', undefined, undefined, generic],
		['link', undefined, { kind: 'constructor' }, generic],
		['match.amount', undefined, { answer: 'maybe' }, generic],
		['rate.set', undefined, { fromOn: '2026-09-01', rateBp: 'x' }, generic],
		['interest.marked', undefined, { amountCents: 100 }, generic]
	])('%s: %j to %j', (action, before, after, said) => {
		expect(account(action, before, after)).toBe(said);
	});

	it('reads a card balance as owed', () => {
		const after = { onDay: '2026-12-10', balanceCents: -50000 };
		expect(account('balance.confirmed', undefined, after, 'card')).toContain('Balance = -$500');
	});
});

describe('historyRow for a panel and a profile', () => {
	const salary = {
		id: 4,
		accountId: 20,
		name: 'Salary',
		amountCents: 250000,
		schedule: 'semimonthly',
		day1: 1,
		day2: 15,
		startOn: '2026-11-01'
	};

	it.each<Case>([
		[
			'budget.amount',
			{ amountCents: 50000 },
			{ amountCents: 0, fromOn: '2026-12-01' },
			'Changed Spending Budget (From Dec 1, 2026): Spending Budget $500 > $0'
		],
		[
			'budget.default',
			{ defaultAccountId: 9 },
			{ defaultAccountId: 20 },
			'Changed Default paying account: Default paying account another account > Everyday'
		],
		[
			'pay.added',
			undefined,
			salary,
			'Added Salary (Pay): Each payment = $2,500; Schedule = On the 1st and 15th from Nov 1, 2026; Arrives in = Everyday'
		],
		[
			'pay.updated',
			salary,
			{ ...salary, amountCents: 260000, stoppedOn: '2027-01-01', accountId: 21 },
			'Changed Salary (Pay): Each payment $2,500 > $2,600; Schedule On the 1st and 15th from Nov 1, 2026 > On the 1st and 15th from Nov 1, 2026, until Jan 1, 2027; Arrives in Everyday > Savings'
		],
		[
			'pay.updated',
			{ ...salary, closedDay: 'before' },
			{ ...salary, closedDay: 'keep' },
			'Changed Salary (Pay): On a weekend or holiday Pay the business day before > Keep the date'
		],
		[
			'pay.missed',
			undefined,
			{ name: 'Salary', payOn: '2026-12-20' },
			'Changed Salary (Pay of Dec 20, 2026): Deposit Expected > Not coming'
		],
		[
			'recurring.paidfrom',
			{ recurringBillId: 7, accountId: 20 },
			{ recurringBillId: 7, accountId: 9 },
			'Changed Bill: Paid from Everyday > another account'
		],
		[
			'financedays.set',
			{ days: [] },
			{ days: [1, 15] },
			'Changed Finance days: Finance days - > 1, 15'
		],
		['financedays.set', { days: [1] }, { days: [] }, 'Changed Finance days: Finance days 1 > -'],
		[
			'aiaccess.set',
			{ access: false, changes: false },
			{ access: true, changes: true },
			'Changed AI access: Allow AI access Off > On; Allow changes Off > On'
		],
		// Anything unexpected reads as a generic change.
		['budget.amount', undefined, { amountCents: 'x' }, generic],
		['budget.default', undefined, { other: 1 }, generic],
		['pay.added', undefined, { name: 'Salary' }, generic],
		['pay.updated', salary, undefined, generic],
		['recurring.paidfrom', undefined, undefined, generic],
		['financedays.set', undefined, { days: 'x' }, generic],
		['aiaccess.set', undefined, {}, generic]
	])('%s: %j to %j', (action, before, after, said) => {
		expect(say(historyRow(entry({ source: 'panel', action, before, after }), names))).toBe(said);
	});
});

describe('who and where', () => {
	const row = (over: Partial<HistoryEntry>) => historyRow(entry(over), names);

	it('names the person from the list, then from the entry, then nobody', () => {
		expect(row({ actor: { id: 1, name: 'Old name' } }).who).toBe('Jordan');
		expect(row({ actor: { id: 42, name: 'Sam' } }).who).toBe('Sam');
		expect(row({ actor: { id: 42, name: '' } }).who).toBe('Someone');
	});

	it('marks a change an AI client made for a person', () => {
		expect(row({ actor: jordan, viaAi: true })).toMatchObject({ who: 'Jordan', ai: true });
		expect(row({ actor: jordan })).toMatchObject({ who: 'Jordan', ai: false });
	});

	it('gives a change no person made to the bank sync or myFi', () => {
		expect(row({ source: 'account', actor: undefined, action: 'account.created' }).who).toBe(
			'Bank sync'
		);
		expect(row({ source: 'account', actor: undefined, action: 'expected.matched' }).who).toBe(
			'myFi'
		);
		expect(row({ actor: undefined }).who).toBe('myFi');
	});

	it('names the place of a change', () => {
		expect(row({}).place).toBe('Home');
		expect(row({ source: 'account', account: everyday }).place).toBe('Everyday');
		expect(row({ source: 'panel', members: [jordan] }).place).toBe('Finance day, Personal');
		expect(row({ source: 'panel', action: 'pay.added', members: [jordan] }).place).toBe('Income');
		expect(row({ source: 'panel', members: [jordan, casey] }).place).toBe(
			'Finance day, Shared with Casey'
		);
		expect(row({ source: 'profile' }).place).toBe('Profile');
	});

	it('keeps rows of different sources apart', () => {
		const e = { id: 1, at: '2026-12-01T10:00:00Z', viaAi: false, action: 'link' };
		const key = (s: 'account' | 'profile') => historyRow(withSource(e, s), names).key;
		expect(key('account')).not.toBe(key('profile'));
	});
});

describe('historyRows', () => {
	const link = (id: number, shownName: string, transactionId: number, at?: string) =>
		entry({
			id,
			source: 'account',
			action: 'link',
			account: { ...everyday, shownName },
			after: { kind: 'payment', transactionId, automatic: false },
			...(at ? { at } : {})
		});

	it('joins the two records of one payment, and no others', () => {
		const rows = historyRows(
			[
				link(5, 'Everyday', 40, '2026-12-13T08:00:00Z'),
				link(4, 'Visa', 40),
				link(3, 'Everyday', 40),
				link(2, 'Everyday', 41)
			],
			names
		);
		expect(rows.map((r) => [r.key, r.place])).toEqual([
			['account-5', 'Everyday'],
			['account-4', 'Visa, Everyday'],
			['account-2', 'Everyday']
		]);
	});
});

describe('byDay', () => {
	it('puts rows under Today, Yesterday and dates, in order', () => {
		const at = (id: number, t: string) => historyRow(entry({ id, at: t }), names);
		const rows = [
			at(4, '2026-12-23T18:00:00Z'),
			at(3, '2026-12-23T12:00:00Z'),
			at(2, '2026-12-22T12:00:00Z'),
			at(1, '2026-12-01T12:00:00Z')
		];
		const days = byDay(rows, new Date('2026-12-23T19:00:00Z'));
		expect(days.map((d) => [d.day, d.rows.length])).toEqual([
			['Today', 2],
			['Yesterday', 1],
			['Dec 1, 2026', 1]
		]);
	});
});

describe('historyLinks', () => {
	const paid = (id: number, action: string, month: string, entryId = 7, over = {}) =>
		entry({ id, action, entryId, month, after: { ...electric, month }, ...over });

	it('opens a payment in the newest month seen for it', () => {
		const links = historyLinks([
			paid(3, 'bill.updated', '2026-12'),
			paid(2, 'bill.updated', '2026-11'),
			paid(1, 'bill.created', '2026-10', 8)
		]);
		expect(links.get('group-3')).toEqual({ entryId: 7, groupId: 5, month: '2026-12' });
		expect(links.get('group-2')).toEqual({ entryId: 7, groupId: 5, month: '2026-12' });
		expect(links.get('group-1')).toEqual({ entryId: 8, groupId: 5, month: '2026-10' });
	});

	it('opens the bill or the transaction that the server names', () => {
		const links = historyLinks([
			paid(3, 'bill.updated', '2026-12', 7, { billId: 40 }),
			paid(2, 'bill.updated', '2026-12', 8, { accountId: 20, transactionId: 300 })
		]);
		expect(links.get('group-3')).toEqual({ billId: 40 });
		expect(links.get('group-2')).toEqual({ accountId: 20, transactionId: 300 });
	});

	it('opens the bill whose payer picked an account', () => {
		const pick = (id: number, billId?: number) =>
			entry({ id, source: 'panel', action: 'recurring.paidfrom', after: { accountId: 9, billId } });
		expect([...historyLinks([pick(2, 7), pick(1)])]).toEqual([['panel-2', { billId: 7 }]]);
	});

	it('opens no deleted payment, and no month change', () => {
		const links = historyLinks([
			paid(3, 'bill.deleted', '2026-11'),
			paid(2, 'bill.created', '2026-11'),
			entry({ id: 1, action: 'month.settled', month: '2026-11' })
		]);
		expect(links.size).toBe(0);
	});
});

describe('a bill', () => {
	const power = {
		id: 7,
		name: 'Power',
		expectedCents: 6500,
		repeat: 'monthly',
		firstOn: '2026-11-21',
		stopped: false,
		paidFromAccountId: 20
	};
	const shared = {
		groupId: 5,
		groupName: 'Home',
		firstOn: '2026-12-21',
		billTypeId: 11,
		billTypeName: 'Household',
		payerId: 2,
		portions: [
			{ personId: 1, bp: 4000 },
			{ personId: 2, bp: 6000 }
		]
	};
	const due = {
		billId: 7,
		name: 'Power',
		scheduledOn: '2026-12-21',
		dueOn: '2026-12-21',
		expectedCents: 6500,
		actualCents: null,
		closed: false,
		comment: ''
	};
	const line = (action: string, before?: Rec, after?: Rec) =>
		say(
			historyRow(
				entry({
					source: 'bill',
					bill: { id: 7, name: 'Power' },
					action,
					before,
					after
				}),
				names
			)
		);
	const cases: Case[] = [
		[
			'bill.added',
			undefined,
			power,
			'Added Power (Bill): Expected amount = $65; First due date = Nov 21, 2026; Repeat = Monthly; Paid from = Everyday'
		],
		[
			'bill.changed',
			power,
			{ ...power, name: 'Electric', expectedCents: 7000, paidFromAccountId: undefined },
			'Changed Electric (Bill): Name Power > Electric; Expected amount $65 > $70; Paid from Everyday > -'
		],
		[
			'bill.changed',
			power,
			{ ...power, split: shared },
			'Changed Power (Bill): Split with - > Home; Bill type - > Household; Paid by - > Casey; Percentages - > Jordan 40%, Casey 60%; Split from - > Dec 21, 2026'
		],
		[
			'bill.changed',
			{ ...power, split: { groupId: 9 } },
			power,
			'Changed Power (Bill): Split with a group > -'
		],
		[
			'bill.stopped',
			power,
			{ ...power, stopped: true },
			'Changed Power (Bill): Repeat Monthly > Stopped'
		],
		[
			'bill.due',
			due,
			{ ...due, dueOn: '2026-12-28', actualCents: 6400, comment: 'Late' },
			'Changed Power (Due Dec 21, 2026): Due date Dec 21, 2026 > Dec 28, 2026; Actual amount - > $64; Comment - > Late'
		],
		[
			'bill.due',
			due,
			{ ...due, closed: true },
			'Changed Power (Due Dec 21, 2026): Paid another way No > Yes'
		],
		[
			'bill.due',
			{ ...due, split: shared },
			{ ...due, split: { ...shared, billTypeId: 12, billTypeName: 'Travel' } },
			'Changed Power (Due Dec 21, 2026): Bill type Household > Travel'
		],
		[
			'bill.due',
			{ ...due, split: shared },
			{ ...due, split: { ...shared, payerId: 1 } },
			'Changed Power (Due Dec 21, 2026): Paid by Casey > Jordan'
		],
		[
			'bill.dueremoved',
			{ ...due, split: { ...shared, portions: undefined } },
			undefined,
			'Removed Power (Due Dec 21, 2026): Expected amount = $65; Bill type = Household; Paid by = Casey'
		],
		[
			'bill.dueremoved',
			{ ...due, comment: 'Skipped' },
			undefined,
			'Removed Power (Due Dec 21, 2026): Expected amount = $65; Comment = Skipped'
		],
		['bill.due', undefined, due, generic],
		['bill.added', undefined, {}, generic],
		['bill.new', power, power, generic]
	];
	it.each(cases)('%s', (action, before, after, said) => {
		expect(line(action, before, after)).toBe(said);
	});

	it('names the group in a record without a split of its own', () => {
		const flat = { ...power, paidFromAccountId: undefined, billTypeId: 11, payerId: 2 };
		const row = historyRow(entry({ action: 'bill.added', after: flat }), names);
		expect(say(row)).toContain('Bill type = Household; Paid by = Casey');
		expect(row.place).toBe('Home');
	});

	it('is a place of its own', () => {
		const e = entry({
			source: 'bill',
			bill: { id: 7, name: 'Power' },
			action: 'bill.added'
		});
		expect(historyRow(e, names).place).toBe('Power');
	});

	it('shows each amount in the currency that its record names', () => {
		const euros = { ...power, currency: 'EUR', expectedCents: 6000 };
		expect(line('bill.changed', power, euros)).toBe(
			'Changed Power (Bill): Expected amount $65 > 60 EUR'
		);
		// The same number in another currency is a change.
		expect(line('bill.changed', power, { ...power, currency: 'EUR' })).toBe(
			'Changed Power (Bill): Expected amount $65 > 65 EUR'
		);
		expect(line('bill.due', due, { ...due, currency: 'EUR' })).toBe(
			'Changed Power (Due Dec 21, 2026): Expected amount $65 > 65 EUR'
		);
	});

	it('says that the currency of an older record is not known', () => {
		const older = { ...power, currency: undefined };
		expect(line('bill.changed', older, { ...older, expectedCents: 125050 })).toBe(
			'Changed Power (Bill): Expected amount 65 (currency not known) > 1,250.50 (currency not known)'
		);
		// One record alone without a currency does not say that the amount changed.
		const flat = { ...power, name: 'Flat power' };
		const renamed = 'Changed Flat power (Bill): Name Power > Flat power';
		expect(line('bill.changed', power, { ...flat, currency: undefined })).toBe(renamed);
		expect(line('bill.changed', older, flat)).toBe(renamed);
	});

	it('opens the bill alone for a due date that was removed', () => {
		const of = (id: number, action: string, before: Rec, after?: Rec) =>
			entry({ id, action, billId: 7, before, after });
		const links = historyLinks([
			of(
				3,
				'bill.due',
				{ ...due, scheduledOn: '2027-01-21' },
				{ ...due, scheduledOn: '2027-01-21' }
			),
			of(2, 'bill.dueremoved', due),
			of(1, 'bill.due', due, due)
		]);
		expect([...links.values()]).toEqual([
			{ billId: 7, due: '2027-01-21' },
			{ billId: 7 },
			{ billId: 7 }
		]);
	});

	it('opens the bill until it is removed', () => {
		const of = (id: number, action: string, over: Partial<HistoryEntry>) =>
			entry({ id, action, after: power, ...over });
		const links = historyLinks([
			of(5, 'bill.changed', { source: 'bill', bill: { id: 7, name: 'Power' } }),
			of(4, 'bill.due', { billId: 7, after: due }),
			of(3, 'bill.changed', { billId: 7 }),
			of(2, 'bill.removed', { billId: 8, before: { ...power, id: 8 }, after: undefined }),
			of(1, 'bill.added', { billId: 8, after: { ...power, id: 8 } })
		]);
		expect([...links]).toEqual([
			['bill-5', { billId: 7 }],
			['group-4', { billId: 7, due: '2026-12-21' }],
			['group-3', { billId: 7 }]
		]);
	});
});

describe('the currency of the amounts of an account', () => {
	const line = (action: string, before?: Rec, after?: Rec) =>
		say(historyRow(entry({ source: 'account', account: everyday, action, before, after }), names));
	const link = { kind: 'payment', description: 'LENDER', amountCents: -5000 };
	const mark = {
		transactionId: 12,
		postedOn: '2026-11-03',
		amountCents: 1000,
		description: 'INTEREST',
		interest: true
	};

	it('is that of the record, not of the account', () => {
		expect(line('link', undefined, { ...link, currency: 'EUR' })).toBe(
			'Linked LENDER (Payment of 50 EUR)'
		);
		expect(line('interest.marked', undefined, { ...mark, currency: 'EUR' })).toContain(
			'(10.00 EUR on Nov 3, 2026)'
		);
		expect(
			line('balance.confirmed', undefined, {
				onDay: '2026-12-10',
				balanceCents: -50000,
				currency: 'EUR'
			})
		).toBe('Confirmed Balance (On Dec 10, 2026): Balance = -500 EUR');
	});

	it('is not known in an older record', () => {
		const older = { currency: undefined };
		expect(line('link', undefined, { ...link, ...older })).toBe(
			'Linked LENDER (Payment of 50 (currency not known))'
		);
		expect(line('interest.marked', undefined, { ...mark, ...older })).toContain(
			'(10.00 (currency not known) on Nov 3, 2026)'
		);
		expect(
			line(
				'planned.set',
				{ dueOn: '2026-12-10', amountCents: 20000, ...older },
				{ dueOn: '2026-12-10', amountCents: 25000, ...older }
			)
		).toBe(
			'Changed Planned payment (Due Dec 10, 2026): Planned payment 200 (currency not known) > 250 (currency not known)'
		);
	});
});
