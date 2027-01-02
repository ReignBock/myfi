import { describe, expect, it } from 'vitest';
import type { components } from './api/schema';
import {
	coverFigure,
	coverText,
	depositChoices,
	depositFigure,
	depositInput,
	depositStep,
	depositStopped,
	depositSuggestionText,
	payoffChoices,
	paysOffRows,
	startingFrom
} from './savingsDeposit';

type Schemas = components['schemas'];
type Deposit = Schemas['SavingsDeposit'];
type Payoff = Schemas['CoveragePayoff'];
type CoverageAccount = Schemas['CoverageAccount'];
type PromoPlan = Schemas['PromoPlan'];
type Account = Schemas['Account'];

const jordan = { id: 1, name: 'Jordan' };
const deposit: Deposit = {
	amountCents: 20000,
	fromAccountId: 1,
	fromAccountName: 'Everyday',
	person: jordan,
	mine: true,
	counts: true
};
const payoff: Payoff = {
	anonymous: false,
	key: 'a4',
	accountId: 4,
	accountName: 'Sofa',
	name: 'Sofa',
	on: '2027-11-01',
	amountCents: 130000,
	amountUnknown: false,
	predicted: false,
	resultPredicted: false,
	covered: false,
	leftCents: 0,
	shortCents: 7040,
	payoffAccountId: 3
};
const rainy: CoverageAccount = {
	accountId: 3,
	name: 'Rainy Day Savings',
	balanceCents: 120000,
	predicted: false,
	depositCents: 20000,
	depositStopped: false,
	depositUnknown: false,
	payoffs: [payoff],
	shortCents: 7040,
	shortCount: 1,
	shortPredicted: false
};
const plan = { accountId: 4, name: 'Sofa', endOn: '2027-12-01' } as PromoPlan;
const say = (parts: { text: string }[] = []) => parts.map((p) => p.text).join('');

describe('coverFigure', () => {
	it('says what is short and names the payoff account, without a date', () => {
		const f = coverFigure(plan, { accounts: [rainy] });
		expect(f).toMatchObject({
			label: 'Savings cover',
			value: 'Short $70.40',
			note: 'from Rainy Day Savings'
		});
		expect(say(f?.help)).toBe(
			'Rainy Day Savings has $1,200.00 now and gets $200.00 each finance day. By the payoff date it should hold enough to pay this off, after any promotions due before it.'
		);
		expect(f?.help?.filter((p) => p.value).map((p) => p.text)).toEqual([
			'Rainy Day Savings',
			'$1,200.00',
			'$200.00'
		]);
	});
	it('says that the account has no deposit', () => {
		const bare = { ...rainy, depositCents: undefined };
		expect(say(coverFigure(plan, { accounts: [bare] })?.help)).toBe(
			'Rainy Day Savings has $1,200.00 now and no Savings deposit. By the payoff date it should hold enough to pay this off, after any promotions due before it.'
		);
	});
	it('says that the deposit of the account does not count', () => {
		const stopped = { ...rainy, depositCents: undefined, depositStopped: true };
		expect(say(coverFigure(plan, { accounts: [stopped] })?.help)).toMatch(
			/^Rainy Day Savings has \$1,200\.00 now, and its Savings deposit does not count\. By /
		);
	});
	it('says nothing about a deposit that could not be read', () => {
		const unknown = {
			...rainy,
			depositCents: undefined,
			depositUnknown: true,
			payoffs: [{ ...payoff, amountUnknown: true, shortCents: 0 }]
		};
		const f = coverFigure(plan, { accounts: [unknown] });
		expect(f?.value).toBe('Unknown');
		expect(say(f?.help)).toBe(
			'Rainy Day Savings has $1,200.00 now. By the payoff date it should hold enough to pay this off, after any promotions due before it.'
		);
	});
	it('tags a result that rests on an estimate, when it is Covered or Short', () => {
		const as = (p: Partial<Payoff>) =>
			coverFigure(plan, {
				accounts: [{ ...rainy, payoffs: [{ ...payoff, resultPredicted: true, ...p }] }]
			})?.tag;
		expect(as({})).toBe('Estimate');
		expect(as({ covered: true, shortCents: 0 })).toBe('Estimate');
		expect(as({ resultPredicted: false })).toBeUndefined();
		expect(as({ amountUnknown: true, shortCents: 0 })).toBeUndefined();
	});
	it('holds its place while the cover loads, when a payoff account shows', () => {
		const paid = { ...plan, payoffAccount: { accountId: 3, name: rainy.name, chosen: false } };
		expect(coverFigure(paid, 'loading')).toEqual({
			label: 'Savings cover',
			value: '',
			loading: true
		});
		expect(coverFigure(plan, 'loading')).toBeUndefined();
		expect(coverFigure(paid, undefined)).toBeUndefined();
		expect(coverFigure({ ...plan, pickPayoffAccount: true }, 'loading')?.value).toBe(
			'Pick an account'
		);
	});
	it('reads Covered, and Unknown without an amount', () => {
		const as = (p: Partial<Payoff>) =>
			coverFigure(plan, { accounts: [{ ...rainy, payoffs: [{ ...payoff, ...p }] }] });
		expect(as({ covered: true, shortCents: 0 })?.value).toBe('Covered');
		expect(as({ amountUnknown: true, shortCents: 0 })?.value).toBe('Unknown');
	});
	it('asks for an account, without a note', () => {
		const f = coverFigure({ ...plan, pickPayoffAccount: true }, { accounts: [rainy] });
		expect(f?.value).toBe('Pick an account');
		expect(f?.note).toBeUndefined();
		expect(f?.help?.length).toBeGreaterThan(0);
	});
	it('tells the promotions of one card apart', () => {
		const laptop = { ...payoff, key: 'p9', promotionId: 9, name: 'Laptop', covered: true };
		const both = { accounts: [{ ...rainy, payoffs: [payoff, laptop] }] };
		expect(coverFigure({ ...plan, promotionId: 9 }, both)?.value).toBe('Covered');
		expect(coverFigure({ ...plan, promotionId: 8 }, both)).toBeUndefined();
		expect(coverFigure(plan, both)?.value).toBe('Short $70.40');
	});
	it('does not show without a payoff account or an answer', () => {
		expect(coverFigure(plan, { accounts: [] })).toBeUndefined();
		expect(coverFigure(plan, undefined)).toBeUndefined();
	});
});

describe('depositFigure', () => {
	it('gives the amount, the From account and what it means', () => {
		expect(depositFigure(deposit, 'USD')).toMatchObject({
			label: 'Savings deposit',
			value: '$200.00',
			note: 'from Everyday'
		});
		expect(say(depositFigure(deposit, 'USD')?.help)).toContain('You move this');
		const caseys = { ...deposit, mine: false, person: { id: 2, name: 'Casey' } };
		expect(say(depositFigure(caseys, 'USD')?.help)).toContain('Casey moves this');
	});
	it('reads None without one', () => {
		expect(depositFigure(undefined, 'USD')).toMatchObject({ value: 'None' });
		expect(depositFigure(undefined, 'USD')?.note).toBeUndefined();
	});
	it('names no account that the reader cannot see, and gives no cause', () => {
		const unseen = {
			...deposit,
			fromAccountId: undefined,
			fromAccountName: undefined,
			mine: false
		};
		expect(depositFigure(unseen, 'USD')?.note).toBeUndefined();
		expect(depositFigure({ ...unseen, counts: false }, 'USD')).toMatchObject({
			value: '$200.00',
			note: 'Not counted now'
		});
	});
	it('does not show on an account in another currency without one', () => {
		expect(depositFigure(undefined, 'EUR')).toBeUndefined();
		expect(depositFigure(deposit, 'EUR')?.value).toBe('$200.00');
	});
});

describe('depositStopped', () => {
	const here = { currency: 'USD', hidden: false, editable: true };
	const stopped = (over: Partial<Deposit>, account = here) =>
		depositStopped({ ...deposit, counts: false, ...over }, account);
	const casey = { mine: false, person: { id: 2, name: "Casey O'Neil" } };

	it('asks its person to set finance days, and names them to others', () => {
		expect(stopped({ reason: 'no-finance-days' })).toEqual({
			text: 'Set your finance days to count this deposit',
			fix: 'finance-days'
		});
		expect(stopped({ reason: 'no-finance-days', ...casey })).toEqual({
			text: "Casey O'Neil has to set finance days to count this deposit"
		});
	});
	it('names the fix of each other reason', () => {
		expect(stopped({ reason: 'no-access', ...casey })).toEqual({
			text: 'Save this deposit again to count it on your finance days',
			fix: 'deposit'
		});
		expect(stopped({ reason: 'other-currency' })).toEqual({
			text: 'Choose a From account in US dollars to count this deposit',
			fix: 'deposit'
		});
		expect(stopped({ reason: 'other-currency' }, { ...here, currency: 'EUR' })).toEqual({
			text: 'Remove this deposit, because this account is not in US dollars',
			fix: 'deposit'
		});
		expect(stopped({ reason: 'hidden' })).toEqual({
			text: 'Show Everyday again to count this deposit',
			fix: 'from'
		});
		expect(stopped({ reason: 'hidden' }, { ...here, hidden: true })).toEqual({
			text: 'Show this account again to count this deposit',
			fix: 'account'
		});
	});
	it('asks someone who can edit the account when the reader cannot', () => {
		const view = { ...here, editable: false };
		for (const reason of ['no-access', 'other-currency'] as const)
			expect(stopped({ reason, ...casey }, view)).toEqual({
				text: 'Someone who can edit this account has to change this deposit to count it'
			});
	});
	it('says nothing while it counts, or without a reason', () => {
		expect(depositStopped(deposit, here)).toBeNull();
		expect(stopped({})).toBeNull();
		expect(depositStopped(undefined, here)).toBeNull();
	});
});

describe('depositStep', () => {
	const step = {
		accountId: 3,
		accountName: 'Rainy Day Savings',
		fromAccountId: 1,
		fromAccountName: 'Everyday',
		amountCents: 20000,
		leftCents: 20000,
		done: false,
		ticked: false,
		arrived: false
	};
	it('says what to move and where from', () => {
		expect(depositStep(step)).toEqual({
			lead: 'Move $200.00 to',
			facts: ['from Everyday'],
			status: null
		});
	});
	it('says what is left once a part arrived', () => {
		expect(depositStep({ ...step, leftCents: 5000 })).toEqual({
			lead: 'Move $50.00 to',
			facts: ['from Everyday', '$50.00 of $200.00 left'],
			status: '$50.00 of $200.00 left'
		});
	});
	it('says when it is done', () => {
		const done = { ...step, leftCents: 0, done: true };
		expect(depositStep(done)).toEqual({
			lead: 'Move $200.00 to',
			facts: ['from Everyday', 'Done'],
			status: 'Done'
		});
	});
	it('says when the money arrived, ticked or not', () => {
		const arrived = { ...step, leftCents: 0, done: true, arrived: true };
		for (const ticked of [true, false])
			expect(depositStep({ ...arrived, ticked })).toMatchObject({
				facts: ['from Everyday', 'Arrived'],
				status: 'Arrived'
			});
	});
});

describe('depositSuggestionText', () => {
	const raise = {
		kind: 'depositRaise' as const,
		accountName: 'Rainy Day Savings',
		amountCents: 23500,
		expectedCents: 20000,
		count: 2
	};
	const correct = { ...raise, kind: 'depositCorrect' as const, amountCents: 15000, count: 0 };
	it('raises the deposit, or sets one', () => {
		expect(depositSuggestionText(raise)).toBe(
			'Raise the Rainy Day Savings deposit to $235.00 to cover 2 promotions.'
		);
		expect(depositSuggestionText({ ...raise, expectedCents: undefined })).toBe(
			'Set a Rainy Day Savings deposit of $235.00 to cover 2 promotions.'
		);
		expect(depositSuggestionText({ ...raise, count: 1, accountName: "Casey's Fund" })).toBe(
			"Raise the Casey's Fund deposit to $235.00 to cover 1 promotion."
		);
	});
	it('corrects the deposit, or names what goes in without one', () => {
		expect(depositSuggestionText(correct)).toBe(
			'Your deposits to Rainy Day Savings look like $150.00 each finance day, not $200.00.'
		);
		expect(depositSuggestionText({ ...correct, expectedCents: undefined })).toBe(
			'Your deposits to Rainy Day Savings look like $150.00 each finance day.'
		);
	});
});

describe('paysOffRows', () => {
	it('lists each promotion with its date, amount and cover', () => {
		const laptop: Payoff = {
			...payoff,
			key: 'p9',
			accountId: 5,
			accountName: 'Visa',
			promotionId: 9,
			name: 'Laptop',
			covered: true,
			shortCents: 0,
			predicted: true,
			resultPredicted: true
		};
		expect(paysOffRows([payoff, laptop])).toEqual([
			{
				key: 'a4',
				name: 'Sofa',
				accountId: 4,
				on: 'Nov 1, 2027',
				amount: '$1,300.00',
				predicted: false,
				cover: 'Short $70.40',
				coverPredicted: false,
				short: true
			},
			{
				key: 'p9',
				name: 'Laptop',
				card: 'Visa',
				accountId: 5,
				on: 'Nov 1, 2027',
				amount: '$1,300.00',
				predicted: true,
				cover: 'Covered',
				coverPredicted: true,
				short: false
			}
		]);
	});
	it('names nothing of a promotion the reader cannot see', () => {
		const hidden = {
			...payoff,
			anonymous: true,
			key: undefined,
			accountId: undefined,
			accountName: undefined,
			name: undefined
		};
		const rows = paysOffRows([hidden, hidden]);
		expect(rows[0]).toMatchObject({ name: 'Another promotion', amount: '$1,300.00' });
		expect(rows[0]?.accountId).toBeUndefined();
		expect(rows[0]?.key).not.toBe(rows[1]?.key);
	});
	it('reads an amount not known', () => {
		const [row] = paysOffRows([
			{ ...payoff, amountUnknown: true, amountCents: 0, shortCents: 0, resultPredicted: true }
		]);
		expect(row).toMatchObject({
			amount: 'Not known',
			cover: 'Unknown',
			coverPredicted: false,
			short: false
		});
	});
});

describe('coverText', () => {
	it('always shows the cents', () => {
		expect(coverText({ ...payoff, shortCents: 120000 })).toBe('Short $1,200.00');
	});
});

describe('the accounts to choose from', () => {
	const account = (id: number, over: Partial<Account>) =>
		({ id, kind: 'checking', currency: 'USD', hidden: false, rights: 'view', ...over }) as Account;
	const list = [
		account(1, {}),
		account(2, { hidden: true }),
		account(3, { kind: 'savings' }),
		account(4, { currency: 'EUR' }),
		account(5, { kind: 'savings', hidden: true }),
		account(6, {})
	];
	it('are checking for a deposit and savings for a payoff, in US dollars and not hidden', () => {
		expect(depositChoices(list).map((a) => a.id)).toEqual([1, 6]);
		expect(payoffChoices(list).map((a) => a.id)).toEqual([3]);
	});

	const panels = [
		{ mine: true, accounts: [{ id: 1 }], defaultAccountId: 1 },
		{ mine: false, accounts: [{ id: 3 }, { id: 6 }], defaultAccountId: 6 }
	];
	it('start on the account of the deposit', () => {
		expect(startingFrom(depositChoices(list), 1, panels, 3)).toBe('1');
	});
	it('start on the default of the panel with the savings account, else of Personal', () => {
		expect(startingFrom(depositChoices(list), undefined, panels, 3)).toBe('6');
		const savingsDefault = [panels[0]!, { ...panels[1]!, defaultAccountId: 3 }];
		expect(startingFrom(depositChoices(list), undefined, savingsDefault, 3)).toBe('1');
	});
	it('start on the only one, else on none', () => {
		expect(startingFrom([{ id: 6 }], undefined, [], 3)).toBe('6');
		expect(startingFrom(depositChoices(list), undefined, [], 3)).toBe('');
		expect(startingFrom(depositChoices(list), 99, [], 3)).toBe('');
	});
});

describe('depositInput', () => {
	it('sets the amount and the account', () => {
		expect(depositInput({ amount: '200', from: '1' }, true)).toEqual({
			set: { amountCents: 20000, fromAccountId: 1 }
		});
	});
	it('removes the deposit when the amount is cleared', () => {
		expect(depositInput({ amount: ' ', from: '1' }, true)).toEqual({ remove: true });
	});
	it('names what is missing', () => {
		expect(depositInput({ amount: '', from: '' }, false)).toEqual({
			errors: { amount: 'Enter an amount like 12.50.', from: 'Choose an account.' }
		});
	});
});
