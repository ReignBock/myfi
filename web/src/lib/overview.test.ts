import { describe, expect, it } from 'vitest';
import {
	accountNote,
	accountHeaderTags,
	bankLine,
	bankLink,
	accountTags,
	attentionHref,
	attentionKey,
	balanceText,
	cashAccounts,
	balanceAccounts,
	debtAmountText,
	debtNote,
	dueGroups,
	dueKey,
	dueStatus,
	overdueText,
	formatMoney,
	groupTotal,
	hiddenAccounts,
	kindLabel,
	landingPath,
	parseView,
	showViews,
	shownCount
} from './overview';

type Kind = 'checking' | 'savings' | 'card' | 'loan' | 'promotion';

function due(
	over: Partial<Parameters<typeof dueStatus>[0]> & { dueOn: string; financeDay?: string }
) {
	return {
		accountId: 1,
		accountName: 'Rewards Card',
		kind: 'card' as Kind,
		amountCents: 128410,
		paidCents: 0,
		covered: false,
		overdue: false,
		handled: false,
		predicted: false,
		sinceOn: '2026-11-18',
		payoff: false,
		...over
	};
}

describe('formatMoney', () => {
	it('shows US dollars as formatCents does', () => {
		expect(formatMoney(642018, 'USD')).toBe('$6,420.18');
		expect(formatMoney(-128410, 'USD')).toBe('-$1,284.10');
	});
	it('shows another currency by its code, never with a dollar sign', () => {
		expect(formatMoney(123456, 'EUR')).toBe('1,234.56 EUR');
		expect(formatMoney(-50, 'CAD')).toBe('-0.50 CAD');
		expect(formatMoney(100000, 'GBP')).toBe('1,000 GBP');
	});
});

describe('balanceText', () => {
	it('shows checking and savings as the balance', () => {
		expect(balanceText({ kind: 'checking', balanceCents: 410255, currency: 'USD' })).toBe(
			'$4,102.55'
		);
		expect(balanceText({ kind: 'savings', balanceCents: -1200, currency: 'USD' })).toBe('-$12');
	});
	it('shows a card, loan or promotion as an amount owed', () => {
		expect(balanceText({ kind: 'card', balanceCents: -128410, currency: 'USD' })).toBe(
			'-$1,284.10'
		);
		expect(balanceText({ kind: 'loan', balanceCents: -500000, currency: 'USD' })).toBe('-$5,000');
		expect(balanceText({ kind: 'promotion', balanceCents: 0, currency: 'USD' })).toBe('$0');
	});
	it('shows money the bank owes on a card as a credit', () => {
		expect(balanceText({ kind: 'card', balanceCents: 2550, currency: 'USD' })).toBe('$25.50');
	});
	it('keeps the currency of an account in another currency', () => {
		expect(balanceText({ kind: 'card', balanceCents: -9900, currency: 'EUR' })).toBe('-99 EUR');
	});
});

describe('kindLabel', () => {
	it('names every kind', () => {
		expect(kindLabel('checking')).toBe('Checking');
		expect(kindLabel('savings')).toBe('Savings');
		expect(kindLabel('card')).toBe('Credit card');
		expect(kindLabel('loan')).toBe('Loan');
		expect(kindLabel('promotion')).toBe('0% promotion');
	});

	it('names a loan by its type, and a loan with none or other as Loan', () => {
		expect(kindLabel('loan', 'mortgage')).toBe('Mortgage');
		expect(kindLabel('loan', 'auto')).toBe('Auto loan');
		expect(kindLabel('loan', 'student')).toBe('Student loan');
		expect(kindLabel('loan', 'personal')).toBe('Personal loan');
		expect(kindLabel('loan', 'other')).toBe('Loan');
		expect(kindLabel('loan', null)).toBe('Loan');
		expect(kindLabel('card', null)).toBe('Credit card');
	});
});

describe('balanceAccounts', () => {
	it('keeps checking and savings of every currency, in order', () => {
		const list = [
			{ id: 1, kind: 'checking' as Kind },
			{ id: 2, kind: 'card' as Kind },
			{ id: 3, kind: 'savings' as Kind },
			{ id: 4, kind: 'promotion' as Kind },
			{ id: 5, kind: 'loan' as Kind }
		];
		expect(balanceAccounts(list).map((a) => a.id)).toEqual([1, 3]);
	});
});

type DebtKind = 'card' | 'loan' | 'promotion' | 'cardPromotion';

function debt(over: { kind: DebtKind; owedCents?: number; endOn?: string; currency?: string }) {
	return { accountId: 7, rights: 'owner' as const, ownerName: 'Jordan', currency: 'USD', ...over };
}

describe('debtNote', () => {
	it('names a card or loan as the account list does', () => {
		expect(debtNote(debt({ kind: 'card' }))).toBe('Credit card');
		expect(debtNote({ ...debt({ kind: 'loan' }), rights: 'view', ownerName: 'Casey' })).toBe(
			'Loan, shared by Casey'
		);
	});
	it('gives a promotion its end date', () => {
		expect(debtNote(debt({ kind: 'cardPromotion', endOn: '2027-02-05' }))).toBe(
			'0% promotion, ends Feb 5, 2027'
		);
		expect(debtNote(debt({ kind: 'promotion', endOn: '2027-02-05', currency: 'EUR' }))).toBe(
			'0% promotion, ends Feb 5, 2027. In EUR, not counted in totals.'
		);
		expect(debtNote(debt({ kind: 'promotion' }))).toBe('0% promotion');
	});
});

describe('debtAmountText', () => {
	const accounts = [
		{ id: 7, kind: 'card' as Kind, balanceCents: 1200, currency: 'USD' },
		{ id: 8, kind: 'card' as Kind, balanceCents: -50000, currency: 'USD' }
	];
	it('shows what is owed, positive', () => {
		expect(
			debtAmountText({ ...debt({ kind: 'card', owedCents: 128410 }), accountId: 8 }, accounts)
		).toBe('-$1,284.10');
		expect(debtAmountText(debt({ kind: 'loan', owedCents: 9900, currency: 'EUR' }), [])).toBe(
			'-99 EUR'
		);
	});
	it('shows a credit from the account balance', () => {
		expect(debtAmountText(debt({ kind: 'card', owedCents: 0 }), accounts)).toBe('$12');
	});
	it('says when a promotion amount is not known', () => {
		expect(debtAmountText(debt({ kind: 'cardPromotion' }), accounts)).toBe('Not known');
	});
	it('shows a card promotion that owes nothing as owing 0, never the card credit', () => {
		expect(debtAmountText(debt({ kind: 'cardPromotion', owedCents: 0 }), accounts)).toBe('$0');
	});
});

describe('cashAccounts', () => {
	it('keeps US dollar checking and savings accounts in order', () => {
		const list = [
			{ id: 1, kind: 'checking' as Kind, currency: 'USD' },
			{ id: 2, kind: 'card' as Kind, currency: 'USD' },
			{ id: 3, kind: 'savings' as Kind, currency: 'USD' },
			{ id: 4, kind: 'savings' as Kind, currency: 'EUR' },
			{ id: 5, kind: 'loan' as Kind, currency: 'USD' }
		];
		expect(cashAccounts(list).map((a) => a.id)).toEqual([1, 3]);
	});
});

describe('overdueText', () => {
	it('says since when, for an item that holds earlier due dates', () => {
		expect(overdueText()).toBe('Overdue');
		expect(overdueText('2026-09-10')).toBe('Overdue since Sep 10, 2026');
	});
});

describe('dueStatus', () => {
	it('says covered, overdue, or how much is paid', () => {
		const on = { dueOn: '2026-12-18' };
		expect(dueStatus(due({ ...on, covered: true, paidCents: 128410 }), 'USD')).toEqual({
			word: 'Covered'
		});
		expect(dueStatus(due({ ...on, overdue: true }), 'USD')).toEqual({ word: 'Overdue' });
		expect(dueStatus(due({ ...on, overdue: true, paidCents: 10000 }), 'USD')).toEqual({
			word: 'Overdue',
			paid: '$100 paid'
		});
		expect(dueStatus(due({ ...on, paidCents: 50000 }), 'USD')).toEqual({
			word: 'Part paid',
			text: '$500 paid'
		});
		expect(dueStatus(due(on), 'USD')).toEqual({ word: 'Not paid yet' });
	});

	it("names the account's currency", () => {
		const part = { dueOn: '2026-12-18', paidCents: 5000 };
		expect(dueStatus(due(part), 'EUR')).toEqual({ word: 'Part paid', text: '50 EUR paid' });
		expect(dueStatus(due({ ...part, overdue: true }), 'EUR')).toEqual({
			word: 'Overdue',
			paid: '50 EUR paid'
		});
	});
});

describe('dueGroups', () => {
	it('lists overdue items first, then each finance day in order', () => {
		const items = [
			due({ accountId: 1, dueOn: '2026-11-10', financeDay: '2026-11-01', overdue: true }),
			due({ accountId: 2, dueOn: '2026-12-18', financeDay: '2026-12-14' }),
			due({ accountId: 3, dueOn: '2026-12-20', financeDay: '2026-12-14' })
		];
		const groups = dueGroups(items, true);
		expect(groups.map((g) => g.title)).toEqual(['Overdue', 'Finance day Dec 14, 2026']);
		expect(groups[0]!.items.map((d) => d.accountId)).toEqual([1]);
		expect(groups[1]!.items.map((d) => d.accountId)).toEqual([2, 3]);
	});
	it('keeps covered items in their group', () => {
		const items = [
			due({ accountId: 2, dueOn: '2026-12-18', financeDay: '2026-12-14', covered: true })
		];
		expect(dueGroups(items, true)).toEqual([{ title: 'Finance day Dec 14, 2026', items }]);
	});
	it('lists by due date without finance days', () => {
		const items = [
			due({ accountId: 1, dueOn: '2026-11-10', overdue: true }),
			due({ accountId: 2, dueOn: '2026-12-18' })
		];
		const groups = dueGroups(items, false);
		expect(groups.map((g) => g.title)).toEqual(['Overdue', 'By due date']);
	});
	it('has no groups when nothing is due', () => {
		expect(dueGroups([], true)).toEqual([]);
	});
});

describe('parseView', () => {
	it('reads mine and treats anything else as ours', () => {
		expect(parseView('mine')).toBe('mine');
		expect(parseView('ours')).toBe('ours');
		expect(parseView(null)).toBe('ours');
		expect(parseView('everyone')).toBe('ours');
	});
});

describe('landingPath', () => {
	it('opens Overview for a person who can see an account', () => {
		expect(landingPath('person', 1)).toBe('/overview');
	});
	it('keeps Splits for a person with no account', () => {
		expect(landingPath('person', 0)).toBe('/splits');
	});
	it('opens the admin pages for an administrator', () => {
		expect(landingPath('admin', 0)).toBe('/admin');
		expect(landingPath('admin', 3)).toBe('/admin');
	});
});

describe('accountNote', () => {
	it('names the kind of an own account', () => {
		expect(
			accountNote({ kind: 'checking', rights: 'owner', ownerName: 'Jordan', currency: 'USD' })
		).toBe('Checking');
	});
	it('names who shared an account', () => {
		expect(accountNote({ kind: 'loan', rights: 'view', ownerName: 'Casey', currency: 'USD' })).toBe(
			'Loan, shared by Casey'
		);
	});
	it('says an account in another currency is left out of totals', () => {
		expect(
			accountNote({ kind: 'savings', rights: 'edit', ownerName: 'Riley', currency: 'EUR' })
		).toBe('Savings, shared by Riley. In EUR, not counted in totals.');
	});
});

describe('accountTags', () => {
	const a = {
		kind: 'checking' as const,
		loanType: null,
		manual: false,
		rights: 'owner' as const,
		ownerName: 'Jordan',
		currency: 'USD'
	};
	it('gives the kind and how it is kept', () => {
		expect(accountTags(a)).toEqual([
			{ text: 'Checking', tone: 'kind' },
			{ text: 'Synced', tone: 'synced' }
		]);
	});
	it('names a loan by its type and marks a manual account', () => {
		expect(accountTags({ ...a, kind: 'loan', loanType: 'auto', manual: true })).toEqual([
			{ text: 'Auto loan', tone: 'kind' },
			{ text: 'Manual', tone: 'manual' }
		]);
	});
	it('adds who shared it and another currency', () => {
		expect(accountTags({ ...a, rights: 'view', ownerName: 'Casey', currency: 'EUR' })).toEqual([
			{ text: 'Checking', tone: 'kind' },
			{ text: 'Synced', tone: 'synced' },
			{ text: 'Shared by Casey', tone: 'shared' },
			{ text: 'EUR, not in totals', tone: 'currency' }
		]);
	});
	it('marks a hidden account', () => {
		expect(accountTags(a, true)).toEqual([
			{ text: 'Checking', tone: 'kind' },
			{ text: 'Synced', tone: 'synced' },
			{ text: 'Hidden', tone: 'hidden' }
		]);
	});
});

describe('attentionKey', () => {
	const at = '2026-12-14T20:59:00Z';
	it('tells apart items of different accounts, kinds, codes and times', () => {
		const keys = [
			attentionKey({ kind: 'kind', accountId: 1, code: '', at }),
			attentionKey({ kind: 'kind', accountId: 2, code: '', at }),
			attentionKey({ kind: 'error', accountId: 1, code: 'con.auth', at }),
			attentionKey({ kind: 'error', connectionId: 7, code: 'con.auth', at }),
			attentionKey({ kind: 'error', connectionId: 7, code: 'http.402', at }),
			attentionKey({ kind: 'error', connectionId: 7, code: 'con.auth', at: '2026-12-15T09:00:00Z' })
		];
		expect(new Set(keys).size).toBe(keys.length);
	});
	it('tells apart a promotion warning and the shortfall warning of one payoff', () => {
		const about = { accountId: 1, promotionId: 3, code: '', at };
		expect(attentionKey({ kind: 'promotion', ...about })).not.toBe(
			attentionKey({ kind: 'shortfall', ...about })
		);
	});
	it('tells apart two bills overdue since one day', () => {
		const about = { kind: 'bill', code: '', at };
		expect(attentionKey({ ...about, billId: 5 })).not.toBe(attentionKey({ ...about, billId: 6 }));
	});
	it('tells apart two due dates of one bill on one day', () => {
		const about = { kind: 'bill', billId: 5, code: '', at };
		expect(attentionKey({ ...about, scheduledOn: '2026-10-20' })).not.toBe(
			attentionKey({ ...about, scheduledOn: '2026-11-20' })
		);
	});
	it('tells apart the warnings of two promotions inside one card', () => {
		const keys = [
			attentionKey({ kind: 'promotion', accountId: 1, code: '', at }),
			attentionKey({ kind: 'promotion', accountId: 1, promotionId: 3, code: '', at }),
			attentionKey({ kind: 'promotion', accountId: 1, promotionId: 4, code: '', at })
		];
		expect(new Set(keys).size).toBe(keys.length);
	});
	it('tells apart the rate warnings of two interest payments on one day', () => {
		const keys = [
			attentionKey({ kind: 'rate', accountId: 1, transactionId: 8, code: '', at }),
			attentionKey({ kind: 'rate', accountId: 1, transactionId: 9, code: '', at })
		];
		expect(new Set(keys).size).toBe(keys.length);
	});
});

describe('dueKey', () => {
	it('tells apart a payment and payoffs due on the same day', () => {
		const keys = [
			dueKey(due({ dueOn: '2026-12-10' })),
			dueKey(due({ dueOn: '2026-12-10', onFinanceDay: true })),
			dueKey(due({ dueOn: '2026-12-10', payoff: true })),
			dueKey(due({ dueOn: '2026-12-10', payoff: true, promotionId: 3 })),
			dueKey(due({ dueOn: '2026-12-10', payoff: true, promotionId: 4 })),
			dueKey(due({ dueOn: '2026-12-10', accountId: 2 }))
		];
		expect(new Set(keys).size).toBe(keys.length);
	});
});

describe('shownCount', () => {
	it('counts only accounts that are not hidden, for the landing page', () => {
		expect(shownCount([{ hidden: true }, { hidden: false }, { hidden: false }])).toBe(2);
		expect(shownCount([{ hidden: true }])).toBe(0);
		expect(landingPath('person', shownCount([{ hidden: true }]))).toBe('/splits');
	});
});

describe('hiddenAccounts', () => {
	it('keeps the hidden accounts the viewer owns, in order', () => {
		const list = [
			{ id: 1, hidden: false, rights: 'owner' },
			{ id: 2, hidden: true, rights: 'owner' },
			{ id: 3, hidden: true, rights: 'edit' },
			{ id: 4, hidden: true, rights: 'owner' }
		];
		expect(hiddenAccounts(list).map((a) => a.id)).toEqual([2, 4]);
	});
});

describe('attentionHref', () => {
	it('opens the account for an item about one account', () => {
		expect(attentionHref({ accountId: 4, connectionId: 2 })).toEqual({ to: 'account', id: 4 });
	});
	it('opens an overdue payment in Splits when there is no bill to open', () => {
		const a = { kind: 'bill', groupId: 3, entryId: 8, on: '2026-10-10' };
		expect(attentionHref(a)).toEqual({ to: 'splits', query: 'group=3&entry=8' });
		expect(attentionHref({ ...a, billId: 5, scheduledOn: '2026-10-10' })).toEqual({
			to: 'bill',
			id: 5,
			query: '?due=2026-10-10'
		});
	});
	it('opens the account of a promotion warning', () => {
		expect(attentionHref({ accountId: 4, promotionId: 9 })).toEqual({ to: 'account', id: 4 });
	});
	it('opens Change rate on the account for a rate warning', () => {
		expect(
			attentionHref({
				kind: 'rate',
				accountId: 7,
				impliedBp: 385,
				rateFrom: '2026-11-01'
			})
		).toEqual({ to: 'account', id: 7, query: '?rate=385&from=2026-11-01' });
	});
	it('opens the savings account the server names for the shortfall warning', () => {
		expect(
			attentionHref({ kind: 'shortfall', accountId: 4, promotionId: 9, savingsAccountId: 12 })
		).toEqual({
			to: 'account',
			id: 12
		});
		// Without a savings account to open, the short payoff's account.
		expect(attentionHref({ kind: 'shortfall', accountId: 4 })).toEqual({ to: 'account', id: 4 });
	});
	it('opens the exact place to handle each kind', () => {
		const at = (over: object) => attentionHref({ accountId: 4, ...over });
		expect(at({ kind: 'kind' })).toEqual({ to: 'account', id: 4, query: '?open=kind' });
		expect(at({ kind: 'details' })).toEqual({ to: 'account', id: 4, query: '?open=details' });
		expect(at({ kind: 'predictions' })).toEqual({
			to: 'account',
			id: 4,
			query: '?open=predictions'
		});
		expect(at({ kind: 'difference', transactionId: 18 })).toEqual({
			to: 'account',
			id: 4,
			query: '?transaction=18'
		});
		expect(at({ kind: 'due', on: '2026-12-20', payoff: true, promotionId: 3 })).toEqual({
			to: 'account',
			id: 4,
			query: `?tab=due&due=${encodeURIComponent('4 2026-12-20 payoff 3')}`
		});
		expect(at({ kind: 'latePay', panel: '1-2' })).toEqual({
			to: 'finance-day',
			query: '?tab=1-2'
		});
	});
	it('opens the due date of an overdue bill, whoever pays it from where', () => {
		const about = { kind: 'bill', billId: 7, scheduledOn: '2026-12-20', on: '2026-12-22' };
		const target = { to: 'bill', id: 7, query: '?due=2026-12-20' };
		expect(attentionHref(about)).toEqual(target);
		expect(attentionHref({ ...about, accountId: 4 })).toEqual(target);
	});
	it('opens Profile for an item about a connection', () => {
		expect(attentionHref({ connectionId: 2 })).toEqual({ to: 'profile' });
		expect(attentionHref({})).toEqual({ to: 'profile' });
	});
});

describe('showViews', () => {
	const own = { rights: 'owner' };
	const shared = { rights: 'view' };
	it('hides Personal and Shared until an account is shared with the person', () => {
		expect(showViews('ours', null)).toBe(false);
		expect(showViews('ours', [])).toBe(false);
		expect(showViews('ours', [own, own])).toBe(false);
		expect(showViews('ours', [own, shared])).toBe(true);
		expect(showViews('ours', [{ rights: 'edit' }])).toBe(true);
	});
	it("shows them in Personal, which lists only the person's own accounts", () => {
		expect(showViews('mine', [own])).toBe(true);
	});
});

describe('groupTotal', () => {
	it('adds the cash in US dollars and leaves other currencies out', () => {
		expect(
			groupTotal([
				{ kind: 'checking', balanceCents: 410255, currency: 'USD' },
				{ kind: 'savings', balanceCents: 258224, currency: 'USD' },
				{ kind: 'savings', balanceCents: 99999, currency: 'EUR' }
			])
		).toEqual({ cents: 668479, owes: false, text: '$6,684.79' });
	});
	it('shows owed kinds as the amount owed, net of a card in credit', () => {
		expect(
			groupTotal([
				{ kind: 'card', balanceCents: -128410, currency: 'USD' },
				{ kind: 'card', balanceCents: -52095, currency: 'USD' },
				{ kind: 'card', balanceCents: 1600, currency: 'USD' }
			])
		).toEqual({ cents: 178905, owes: true, text: '-$1,789.05' });
	});
	it('shows a net credit on owed kinds as a credit', () => {
		expect(groupTotal([{ kind: 'card', balanceCents: 1200, currency: 'USD' }])).toEqual({
			cents: 1200,
			owes: false,
			text: '$12'
		});
	});
});

describe('accountHeaderTags', () => {
	const a = {
		kind: 'checking' as const,
		loanType: null,
		manual: false,
		rights: 'owner',
		ownerName: 'Jordan',
		currency: 'USD',
		hidden: false,
		bankName: 'Example Bank',
		name: 'Bills Checking',
		shownName: 'Bills Checking'
	};
	it('gives a synced account its bank, and leaves Synced to the sync status', () => {
		expect(accountHeaderTags(a)).toEqual([
			{ text: 'Checking', tone: 'kind' },
			{ text: 'Example Bank', tone: 'bank' }
		]);
	});
	it('says Manual, the rights shared, another currency, and Hidden', () => {
		expect(
			accountHeaderTags({
				...a,
				kind: 'loan',
				loanType: 'mortgage',
				manual: true,
				rights: 'view',
				ownerName: 'Casey',
				currency: 'EUR',
				hidden: true
			})
		).toEqual([
			{ text: 'Mortgage', tone: 'kind' },
			{ text: 'Manual', tone: 'manual' },
			{ text: 'Shared by Casey, view only', tone: 'shared' },
			{ text: 'EUR, not in totals', tone: 'currency' },
			{ text: 'Hidden', tone: 'hidden' }
		]);
		expect(accountHeaderTags({ ...a, rights: 'edit', ownerName: 'Casey' })[2]).toEqual({
			text: 'Shared by Casey, you can edit',
			tone: 'shared'
		});
	});
});

describe('bankLink', () => {
	it('prefers the saved login page, then the website, then nothing', () => {
		const bankSite = 'https://bank.example';
		const loginLink = 'https://bank.example/login';
		expect(bankLink({ bankSite, loginLink })).toEqual({ href: loginLink, text: 'Log in' });
		expect(bankLink({ bankSite })).toEqual({ href: bankSite, text: 'Bank website' });
		expect(bankLink({})).toBeNull();
	});
});

describe('bankLine', () => {
	it("names the bank, and the bank's name for the account only when renamed", () => {
		const a = { bankName: 'Example Bank', name: 'Bills Checking', shownName: 'Bills Checking' };
		expect(bankLine(a)).toBe('Example Bank');
		expect(bankLine({ ...a, shownName: 'Bills' })).toBe('Example Bank, Bills Checking');
	});
});
