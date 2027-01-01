// The overview: how its amounts and amounts due read, and where a person
// lands after sign-in. The server does every sum; the page only shows them.

import type { components } from './api/schema';
import { formatCents } from './money.ts';
import { rateWarningQuery } from './savings.ts';
import { entryQuery } from './splitEntry.ts';
import { formatDate } from './dates.svelte.ts';

type Kind = components['schemas']['AccountKind'];
type Due = components['schemas']['Due'];

export type View = 'ours' | 'mine';

/** The view from ?view=: mine, else ours (the API's default). */
export function parseView(s: string | null): View {
	return s === 'mine' ? 'mine' : 'ours';
}

/**
 * Whether the page shows the Personal and Shared switch. Shared lists the
 * person's accounts and those shared with them; Personal only their own.
 * Until an account is shared with them the two are the same, so the switch
 * stays away. Personal (mine) lists no shared account, so it always keeps
 * the way back to Shared. accounts is null while loading.
 */
export function showViews(view: View, accounts: { rights: string }[] | null): boolean {
	if (view === 'mine') return true;
	return (accounts ?? []).some((a) => a.rights !== 'owner');
}

/**
 * Cents in an account's currency. US dollars read as formatCents does;
 * another currency reads like "1,234.56 EUR", so it never looks like dollars.
 */
export function formatMoney(c: number, currency: string): string {
	if (currency === 'USD') return formatCents(c);
	const dollars = formatCents(c).replace('$', '');
	return `${dollars} ${currency}`;
}

const owedKinds = new Set<Kind>(['card', 'loan', 'promotion']);

/**
 * An account's balance as people read it, signed: what a card, loan or
 * promotion owes is negative ("-$1,284.10"), a credit positive.
 */
export function balanceText(a: { kind: Kind; balanceCents: number; currency: string }): string {
	return formatMoney(a.balanceCents, a.currency);
}

const kindLabels: Record<Kind, string> = {
	checking: 'Checking',
	savings: 'Savings',
	card: 'Credit card',
	loan: 'Loan',
	promotion: '0% promotion'
};

type LoanType = components['schemas']['LoanType'];

const loanLabels: Record<LoanType, string> = {
	mortgage: 'Mortgage',
	auto: 'Auto loan',
	student: 'Student loan',
	personal: 'Personal loan',
	other: 'Loan'
};

/** The name of an account kind. A loan is named by its type when it has one. */
export function kindLabel(k: Kind, loanType?: LoanType | null): string {
	if (k === 'loan' && loanType) return loanLabels[loanType];
	return kindLabels[k];
}

/**
 * What the overview says under an account: its kind, who shared it when it
 * is not the viewer's own, and that another currency is left out of totals.
 */
export function accountNote(a: {
	kind: Kind;
	loanType?: LoanType | null;
	rights: string;
	ownerName: string;
	currency: string;
}): string {
	let note = kindLabel(a.kind, a.loanType);
	if (a.rights !== 'owner') note += `, shared by ${a.ownerName}`;
	if (a.currency !== 'USD') note += `. In ${a.currency}, not counted in totals.`;
	return note;
}

export type TagTone =
	| 'kind'
	| 'bank'
	| 'synced'
	| 'manual'
	| 'shared'
	| 'currency'
	| 'hidden'
	| 'estimate'
	| 'past'
	| 'current'
	| 'upcoming';
export type Tag = { text: string; tone: TagTone };

/**
 * The tags after an account's name on Accounts: its kind (a loan by its
 * type), Synced or Manual, who shared it, another currency, and Hidden. A
 * predicted balance is tagged Estimate beside the amount instead.
 */
export function accountTags(
	a: Parameters<typeof accountNote>[0] & { manual: boolean },
	hidden = false
): Tag[] {
	const tags: Tag[] = [
		{ text: kindLabel(a.kind, a.loanType), tone: 'kind' },
		a.manual ? { text: 'Manual', tone: 'manual' } : { text: 'Synced', tone: 'synced' }
	];
	if (a.rights !== 'owner') tags.push({ text: `Shared by ${a.ownerName}`, tone: 'shared' });
	if (a.currency !== 'USD') tags.push({ text: `${a.currency}, not in totals`, tone: 'currency' });
	if (hidden) tags.push({ text: 'Hidden', tone: 'hidden' });
	return tags;
}

/**
 * A group of one kind's accounts in total, for its heading on Accounts: the
 * US dollar balances added up, read as balanceText reads one account. Other
 * currencies count in no total. cents is the amount shown, never negative
 * for an amount owed.
 */
export function groupTotal(list: { kind: Kind; balanceCents: number; currency: string }[]): {
	cents: number;
	owes: boolean;
	text: string;
} {
	const usd = list.filter((a) => a.currency === 'USD');
	const sum = usd.reduce((t, a) => t + a.balanceCents, 0);
	const kind = list[0]?.kind ?? 'checking';
	const owes = owedKinds.has(kind) && sum <= 0;
	return {
		cents: owes ? -sum : sum,
		owes,
		text: balanceText({ kind, balanceCents: sum, currency: 'USD' })
	};
}

/** The accounts that make up cash right now: US dollar checking and savings. */
export function cashAccounts<T extends { kind: Kind; currency: string }>(list: T[]): T[] {
	return list.filter(
		(a) => (a.kind === 'checking' || a.kind === 'savings') && a.currency === 'USD'
	);
}

/**
 * The accounts under Current balance: checking and savings, every currency.
 * Only the server's total leaves other currencies out.
 */
export function balanceAccounts<T extends { kind: Kind }>(list: T[]): T[] {
	return list.filter((a) => !owedKinds.has(a.kind));
}

type DebtItem = Pick<
	components['schemas']['DebtItem'],
	'accountId' | 'kind' | 'owedCents' | 'endOn' | 'currency' | 'rights' | 'ownerName'
>;

/**
 * What a debt row says under its name. A card or loan reads as in the
 * account list; a 0% promotion, an account or inside a card, gives its end
 * date: "0% promotion, ends Feb 5, 2027".
 */
export function debtNote(d: Omit<DebtItem, 'accountId' | 'owedCents'>): string {
	if (d.kind === 'card' || d.kind === 'loan') return accountNote({ ...d, kind: d.kind });
	let note = kindLabel('promotion');
	if (d.endOn) note += `, ends ${formatDate(d.endOn)}`;
	if (d.rights !== 'owner') note += `, shared by ${d.ownerName}`;
	if (d.currency !== 'USD') note += `. In ${d.currency}, not counted in totals.`;
	return note;
}

/**
 * What a debt row owes, as a negative amount: "-$1,284.10". An account in
 * credit owes 0, so it reads from its balance in accounts as balanceText
 * does: "$12". A
 * promotion whose amount is not known reads "Not known".
 */
export function debtAmountText(
	d: Pick<DebtItem, 'accountId' | 'kind' | 'owedCents' | 'currency'>,
	accounts: { id: number; kind: Kind; balanceCents: number; currency: string }[]
): string {
	if (d.owedCents == null) return 'Not known';
	if (d.owedCents === 0 && d.kind !== 'cardPromotion') {
		const a = accounts.find((x) => x.id === d.accountId);
		if (a && a.balanceCents > 0) return balanceText(a);
	}
	return formatMoney(-d.owedCents, d.currency);
}

/** The words for where an amount due stands. */
export type StatusWord = 'Covered' | 'Overdue' | 'Part paid' | 'Not paid yet';

/** "Overdue", and since when for a card's item that holds earlier due dates. */
export function overdueText(since?: string): string {
	return since ? `Overdue since ${formatDate(since)}` : 'Overdue';
}

/**
 * Where an amount due stands: its tag's word, the text the tag shows when it
 * is not the word ("$50 paid"), and what is paid of an overdue one. currency is
 * the account's.
 */
export function dueStatus(
	d: Due,
	currency: string
): { word: StatusWord; text?: string; paid?: string } {
	if (d.covered) return { word: 'Covered' };
	const paid = d.paidCents > 0 ? `${formatMoney(d.paidCents, currency)} paid` : undefined;
	if (d.overdue) return paid ? { word: 'Overdue', paid } : { word: 'Overdue' };
	return paid ? { word: 'Part paid', text: paid } : { word: 'Not paid yet' };
}

type DueGroup = { title: string; items: Due[] };

/**
 * The due list in groups: overdue items first, then one group per finance
 * day, oldest first. Without finance days the rest is one group by due date.
 * Each group keeps the server's order.
 */
export function dueGroups(due: Due[], financeDaysSet: boolean): DueGroup[] {
	const groups: DueGroup[] = [];
	const overdue = due.filter((d) => d.overdue);
	if (overdue.length > 0) groups.push({ title: 'Overdue', items: overdue });
	const rest = due.filter((d) => !d.overdue);
	if (!financeDaysSet) {
		if (rest.length > 0) groups.push({ title: 'By due date', items: rest });
		return groups;
	}
	const byDay = new Map<string, Due[]>();
	for (const d of rest) {
		const key = d.financeDay ?? '';
		byDay.set(key, [...(byDay.get(key) ?? []), d]);
	}
	for (const key of [...byDay.keys()].sort()) {
		const title = key ? `Finance day ${formatDate(key)}` : 'By due date';
		groups.push({ title, items: byDay.get(key)! });
	}
	return groups;
}

/**
 * Where sign-in lands: the admin pages for an administrator, Overview for a
 * person who can see an account, else Splits. Overview never sends anyone
 * on, so the choice cannot loop.
 */
export function landingPath(
	kind: string,
	accountCount: number
): '/admin' | '/overview' | '/splits' {
	if (kind === 'admin') return '/admin';
	return accountCount > 0 ? '/overview' : '/splits';
}

/**
 * A key for a Needs attention item: its kind, its account (or connection),
 * promotion, interest payment, and bill with the due date's scheduled date, its
 * code and its time. Two items never share them all: two due dates of a bill can
 * be moved to one day.
 */
export function attentionKey(a: {
	kind: string;
	accountId?: number;
	connectionId?: number;
	promotionId?: number;
	transactionId?: number;
	billId?: number;
	scheduledOn?: string;
	code: string;
	at: string;
}): string {
	const about = a.accountId != null ? `a${a.accountId}` : `c${a.connectionId ?? ''}`;
	return `${a.kind} ${about} p${a.promotionId ?? ''} t${a.transactionId ?? ''} b${a.billId ?? ''} ${a.scheduledOn ?? ''} ${a.code} ${a.at}`;
}

/**
 * A key for an amount due: its account and date, and for a payoff its
 * promotion. A card's payment, a payoff and a finance day's extra payment can
 * fall on one day.
 */
export function dueKey(d: {
	accountId: number;
	dueOn: string;
	payoff: boolean;
	promotionId?: number;
	onFinanceDay?: boolean;
}): string {
	const payoff = d.payoff ? ` payoff ${d.promotionId ?? ''}` : '';
	return `${d.accountId} ${d.dueOn}${payoff}${d.onFinanceDay ? ' finance day' : ''}`;
}

/**
 * How many accounts count for the landing page: those that are not hidden.
 * A person whose only accounts are hidden keeps Splits.
 */
export function shownCount(list: { hidden: boolean }[]): number {
	return list.filter((a) => !a.hidden).length;
}

/**
 * The viewer's own hidden accounts, in the server's order. The overview
 * leaves them out of every total and lists them apart, so their owner can
 * open them and show them again.
 */
export function hiddenAccounts<T extends { hidden: boolean; rights: string }>(list: T[]): T[] {
	return list.filter((a) => a.hidden && a.rights === 'owner');
}

type AttentionTarget =
	| { to: 'account'; id: number; query?: string }
	| { to: 'finance-day'; query: string }
	| { to: 'bill'; id: number; query: string }
	| { to: 'splits'; query: string }
	| { to: 'profile' };

/**
 * Where an alert or a warning leads, as close as it gets to the control that
 * handles it: the finance day panel that asks, or its account when it is about
 * one, with the panel, the amount due or the transaction to open (a
 * promotion warning opens the account with the promotion, a rate warning
 * opens Change rate filled in), else Profile, where the connection is. The
 * shortfall warning opens the savings account the server names, in every
 * view; without one, the short payoff's account. An overdue bill opens its due
 * date on the bill, or its payment in Splits when the person cannot open the bill.
 */
export function attentionHref(a: {
	kind?: string;
	accountId?: number;
	connectionId?: number;
	promotionId?: number;
	impliedBp?: number;
	rateFrom?: string;
	savingsAccountId?: number;
	transactionId?: number;
	panel?: string;
	on?: string;
	payoff?: boolean;
	billId?: number;
	scheduledOn?: string;
	groupId?: number;
	entryId?: number;
}): AttentionTarget {
	if (a.kind === 'latePay' || a.kind === 'link')
		return { to: 'finance-day', query: `?tab=${encodeURIComponent(a.panel ?? 'mine')}` };
	if (a.kind === 'shortfall' && a.savingsAccountId != null)
		return { to: 'account', id: a.savingsAccountId };
	if (a.kind === 'bill' && a.billId != null)
		return { to: 'bill', id: a.billId, query: `?due=${a.scheduledOn ?? a.on}` };
	if (a.kind === 'bill' && a.groupId != null && a.entryId != null)
		return { to: 'splits', query: entryQuery(a.groupId, a.entryId) };
	if (a.accountId == null) return { to: 'profile' };
	if (a.kind === 'rate') return { to: 'account', id: a.accountId, query: rateWarningQuery(a) };
	if (a.kind === 'kind' || a.kind === 'details' || a.kind === 'predictions')
		return { to: 'account', id: a.accountId, query: `?open=${a.kind}` };
	if (a.kind === 'difference')
		return { to: 'account', id: a.accountId, query: `?transaction=${a.transactionId}` };
	if (a.kind === 'due') {
		const key = dueKey({
			accountId: a.accountId,
			dueOn: a.on ?? '',
			payoff: !!a.payoff,
			promotionId: a.promotionId
		});
		return { to: 'account', id: a.accountId, query: `?tab=due&due=${encodeURIComponent(key)}` };
	}
	return { to: 'account', id: a.accountId };
}

/**
 * The tags under an account's name on its screen: its kind, its bank
 * (bankLine) or Manual, who shared it and with what rights, another
 * currency, and Hidden. A synced account has no Synced tag: its sync status
 * says so.
 */
export function accountHeaderTags(
	a: Parameters<typeof accountNote>[0] &
		Parameters<typeof bankLine>[0] & { manual: boolean; hidden: boolean }
): Tag[] {
	const tags: Tag[] = [{ text: kindLabel(a.kind, a.loanType), tone: 'kind' }];
	if (a.manual) tags.push({ text: 'Manual', tone: 'manual' });
	else tags.push({ text: bankLine(a), tone: 'bank' });
	if (a.rights !== 'owner') {
		const can = a.rights === 'edit' ? 'you can edit' : 'view only';
		tags.push({ text: `Shared by ${a.ownerName}, ${can}`, tone: 'shared' });
	}
	if (a.currency !== 'USD') tags.push({ text: `${a.currency}, not in totals`, tone: 'currency' });
	if (a.hidden) tags.push({ text: 'Hidden', tone: 'hidden' });
	return tags;
}

/**
 * The link to an account's bank in its header: the login page someone saved,
 * else the bank's website from SimpleFIN, which may not be where people sign
 * in, so its text says so. Null without either.
 */
export function bankLink(a: {
	loginLink?: string;
	bankSite?: string;
}): { href: string; text: string } | null {
	if (a.loginLink) return { href: a.loginLink, text: 'Log in' };
	if (a.bankSite) return { href: a.bankSite, text: 'Bank website' };
	return null;
}

/**
 * The bank on a synced account's sync line: the bank's name, then the
 * bank's own name for the account when someone renamed it in myFi (else it
 * repeats the title).
 */
export function bankLine(a: { bankName: string; name: string; shownName: string }): string {
	return a.shownName === a.name ? a.bankName : `${a.bankName}, ${a.name}`;
}
