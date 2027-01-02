// Savings deposits and payoff accounts: how the deposit of a savings account, the
// promotions it pays off, Savings cover, the step on the finance day and the two
// suggestions read, and the choices of their forms. The server works out every
// amount; the pages only show them.

import type { HelpPart } from './account.ts';
import type { FigureData } from './accountFigures.ts';
import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';
import { figureMoney, parseDollars } from './money.ts';

type Schemas = components['schemas'];
type Account = Schemas['Account'];
type Attention = Schemas['Attention'];
type BudgetPanel = Schemas['BudgetPanel'];
type Coverage = Schemas['SavingsCoverage'];
type CoverageAccount = Schemas['CoverageAccount'];
type Payoff = Schemas['CoveragePayoff'];
type PromoPlan = Schemas['PromoPlan'];
type SavingsDeposit = Schemas['SavingsDeposit'];
type DepositStep = Schemas['DepositStep'];

/** Whether the payoff account holds a payoff: "Covered", "Short $70.40" or "Unknown". */
export function coverText(p: Pick<Payoff, 'amountUnknown' | 'covered' | 'shortCents'>): string {
	if (p.amountUnknown) return 'Unknown';
	return p.covered ? 'Covered' : `Short ${figureMoney(p.shortCents)}`;
}

function coverHelp(a: CoverageAccount): HelpPart[] {
	let deposit: HelpPart[];
	if (a.depositCents != null)
		deposit = [
			{ text: ' now and gets ' },
			{ text: figureMoney(a.depositCents), value: true },
			{ text: ' each finance day.' }
		];
	else if (a.depositUnknown) deposit = [{ text: ' now.' }];
	else if (a.depositStopped) deposit = [{ text: ' now, and its Savings deposit does not count.' }];
	else deposit = [{ text: ' now and no Savings deposit.' }];
	return [
		{ text: a.name, value: true },
		{ text: ' has ' },
		{ text: figureMoney(a.balanceCents), value: true },
		...deposit,
		{
			text: ' By the payoff date it should hold enough to pay this off, after any promotions due before it.'
		}
	];
}

/** Whether Covered or Short rests on an estimate. */
function coverPredicted(p: Pick<Payoff, 'amountUnknown' | 'resultPredicted'>): boolean {
	return p.resultPredicted && !p.amountUnknown;
}

/**
 * Savings cover of a promotion, or nothing when the person sees no payoff account
 * for it, or nothing is left to pay off. While the cover loads, it holds its place.
 */
export function coverFigure(
	plan: Pick<PromoPlan, 'accountId' | 'promotionId' | 'pickPayoffAccount' | 'payoffAccount'>,
	coverage: Pick<Coverage, 'accounts'> | 'loading' | undefined
): FigureData | undefined {
	if (plan.pickPayoffAccount)
		return {
			label: 'Savings cover',
			value: 'Pick an account',
			help: [{ text: 'Whether the savings account that pays this off should hold enough in time.' }]
		};
	if (coverage === 'loading')
		return plan.payoffAccount ? { label: 'Savings cover', value: '', loading: true } : undefined;
	for (const a of coverage?.accounts ?? []) {
		const p = a.payoffs.find(
			(x) => x.accountId === plan.accountId && x.promotionId === plan.promotionId
		);
		if (p)
			return {
				label: 'Savings cover',
				value: coverText(p),
				...(coverPredicted(p) ? { tag: 'Estimate' as const } : {}),
				note: `from ${a.name}`,
				help: coverHelp(a)
			};
	}
	return undefined;
}

/**
 * The Savings deposit of a savings account. currency is the account's: one that is
 * not in US dollars takes no new deposit, so without one it has no figure.
 */
export function depositFigure(
	d: SavingsDeposit | undefined,
	currency: string
): FigureData | undefined {
	const label = 'Savings deposit';
	const plans = 'myFi plans it and never moves money.';
	if (!d) {
		if (currency !== 'USD') return undefined;
		return {
			label,
			value: 'None',
			help: [{ text: `What goes into this account on each finance day. ${plans}` }]
		};
	}
	const figure: FigureData = {
		label,
		value: figureMoney(d.amountCents),
		help: d.mine
			? [{ text: `You move this into the account on each of your finance days. ${plans}` }]
			: [
					{ text: d.person.name, value: true },
					{ text: ` moves this into the account on each of their finance days. ${plans}` }
				]
	};
	if (d.fromAccountName) figure.note = `from ${d.fromAccountName}`;
	else if (!d.counts) figure.note = 'Not counted now';
	return figure;
}

/** Where a deposit that does not count is put right. */
type DepositFix = 'finance-days' | 'deposit' | 'from' | 'account';

/**
 * What makes a deposit count again, and where, or null while it counts and when the
 * server gives the reader no reason. Without fix the reader cannot do it.
 */
export function depositStopped(
	d: SavingsDeposit | undefined,
	account: { currency: string; hidden: boolean; editable: boolean }
): { text: string; fix?: DepositFix } | null {
	if (!d || d.counts || !d.reason) return null;
	switch (d.reason) {
		case 'no-finance-days':
			return d.mine
				? { text: 'Set your finance days to count this deposit', fix: 'finance-days' }
				: { text: `${d.person.name} has to set finance days to count this deposit` };
		case 'hidden':
			return account.hidden
				? { text: 'Show this account again to count this deposit', fix: 'account' }
				: { text: `Show ${d.fromAccountName} again to count this deposit`, fix: 'from' };
	}
	if (!account.editable)
		return { text: 'Someone who can edit this account has to change this deposit to count it' };
	if (d.reason === 'no-access')
		return { text: 'Save this deposit again to count it on your finance days', fix: 'deposit' };
	return {
		text:
			account.currency === 'USD'
				? 'Choose a From account in US dollars to count this deposit'
				: 'Remove this deposit, because this account is not in US dollars',
		fix: 'deposit'
	};
}

/**
 * A Savings deposit of a finance day: the words before the savings account's name,
 * the facts under them, and its status, null while nothing of it is moved. The words
 * say what is still to move, and all of it once it is done.
 */
export function depositStep(d: DepositStep): {
	lead: string;
	facts: string[];
	status: string | null;
} {
	let status: string | null = null;
	if (d.arrived) status = 'Arrived';
	else if (d.done) status = 'Done';
	else if (d.leftCents < d.amountCents)
		status = `${figureMoney(d.leftCents)} of ${figureMoney(d.amountCents)} left`;
	return {
		lead: `Move ${figureMoney(d.done ? d.amountCents : d.leftCents)} to`,
		facts: [`from ${d.fromAccountName}`, ...(status ? [status] : [])],
		status
	};
}

/** Whether an item suggests a Savings deposit, to accept or dismiss. */
export function isDepositSuggestion(a: Pick<Attention, 'kind'>): boolean {
	return a.kind === 'depositRaise' || a.kind === 'depositCorrect';
}

/** The sentence of a suggestion to change a Savings deposit, or to set the first one. */
export function depositSuggestionText(
	a: Pick<Attention, 'kind' | 'accountName' | 'amountCents' | 'expectedCents' | 'count'>
): string {
	const amount = figureMoney(a.amountCents ?? 0);
	const now = a.expectedCents;
	if (a.kind === 'depositRaise') {
		const covers = `to cover ${a.count} ${a.count === 1 ? 'promotion' : 'promotions'}.`;
		return now != null
			? `Raise the ${a.accountName} deposit to ${amount} ${covers}`
			: `Set a ${a.accountName} deposit of ${amount} ${covers}`;
	}
	const looks = `Your deposits to ${a.accountName} look like ${amount} each finance day`;
	return now != null ? `${looks}, not ${figureMoney(now)}.` : `${looks}.`;
}

type PaysOffRow = {
	key: string;
	name: string;
	/** The card that holds it. */
	card?: string;
	/** The account that opens it, for a reader who sees it. */
	accountId?: number;
	on: string;
	amount: string;
	predicted: boolean;
	cover: string;
	/** The cover rests on an estimate. */
	coverPredicted: boolean;
	short: boolean;
};

/** The promotions that a savings account pays off, in the server's order. */
export function paysOffRows(payoffs: Payoff[]): PaysOffRow[] {
	return payoffs.map((p, i) => ({
		key: p.key ?? `other ${i}`,
		name: p.anonymous ? 'Another promotion' : (p.name ?? ''),
		...(p.promotionId != null ? { card: p.accountName } : {}),
		...(p.accountId != null ? { accountId: p.accountId } : {}),
		on: formatDate(p.on),
		amount: p.amountUnknown ? 'Not known' : figureMoney(p.amountCents),
		predicted: p.predicted,
		cover: coverText(p),
		coverPredicted: coverPredicted(p),
		short: !p.amountUnknown && !p.covered
	}));
}

type Candidate = Pick<Account, 'kind' | 'currency' | 'hidden'>;

/** The accounts a Savings deposit can come from: checking, in US dollars, not hidden. */
export function depositChoices<T extends Candidate>(list: T[]): T[] {
	return list.filter((a) => a.kind === 'checking' && a.currency === 'USD' && !a.hidden);
}

/** The accounts that can pay off a promotion: savings, in US dollars, not hidden. */
export function payoffChoices<T extends Candidate>(list: T[]): T[] {
	return list.filter((a) => a.kind === 'savings' && a.currency === 'USD' && !a.hidden);
}

/**
 * The From account the form starts on, as its select holds it: the deposit's own, else
 * the default paying account of the panel with the savings account, else of Personal,
 * else the only choice, else none.
 */
export function startingFrom(
	choices: { id: number }[],
	from: number | undefined,
	panels: (Pick<BudgetPanel, 'mine' | 'defaultAccountId'> & { accounts: { id: number }[] })[],
	savingsId: number
): string {
	const offered = (id: number | undefined) => choices.some((c) => c.id === id);
	const defaults = [
		panels.find((p) => p.accounts.some((a) => a.id === savingsId)),
		panels.find((p) => p.mine)
	].map((p) => p?.defaultAccountId);
	// A From account the form cannot offer is for the person to replace.
	const id = from != null ? [from].find(offered) : (defaults.find(offered) ?? onlyOne(choices)?.id);
	return id != null ? String(id) : '';
}

function onlyOne<T>(list: T[]): T | undefined {
	return list.length === 1 ? list[0] : undefined;
}

export type DepositForm = { amount: string; from: string };

/** The deposit form as the API takes it. A cleared amount removes the deposit there is. */
export function depositInput(
	f: DepositForm,
	exists: boolean
):
	| { set: Schemas['SavingsDepositInput'] }
	| { remove: true }
	| { errors: Partial<Record<keyof DepositForm, string>> } {
	if (exists && f.amount.trim() === '') return { remove: true };
	const errors: Partial<Record<keyof DepositForm, string>> = {};
	const amount = parseDollars(f.amount);
	if ('error' in amount) errors.amount = amount.error;
	if (!f.from) errors.from = 'Choose an account.';
	if ('error' in amount || errors.from) return { errors };
	return { set: { amountCents: amount.cents, fromAccountId: Number(f.from) } };
}
