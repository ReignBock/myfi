import { describe, expect, it } from 'vitest';
import {
	accountHistoryText,
	billLink,
	historyNames,
	historyText,
	latestBillMonths,
	type AccountHistoryEntry,
	type HistoryEntry
} from './historyText';

const jordan = { id: 1, name: 'Jordan' };
const casey = { id: 2, name: 'Casey' };
const names = new Map([
	[1, 'Jordan'],
	[2, 'Casey'],
	[3, 'Riley']
]);
const types = new Map([
	[10, 'Utilities'],
	[11, 'Household']
]);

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

function entry(over: Partial<HistoryEntry>): HistoryEntry {
	return {
		id: 1,
		at: '2026-12-12T14:05:00Z',
		viaAi: false,
		actor: casey,
		kind: 'bill.created',
		billId: 7,
		month: '2026-11',
		before: null,
		after: null,
		...over
	};
}

function updated(after: Record<string, unknown>, before: Record<string, unknown> = electric) {
	return historyText(
		entry({ kind: 'bill.updated', before, after: { ...before, ...after } }),
		names,
		types
	);
}

describe('historyText', () => {
	it('bill.created names the actor and the payee', () => {
		const t = historyText(entry({ kind: 'bill.created', after: electric }), names, types);
		expect(t.title).toBe('Casey added Electric');
		expect(t.changes).toEqual(['Amount $180', 'Paid by Jordan', 'Split Jordan 50%, Casey 50%']);
	});

	it('bill.created by the recurring bill generator reads Recurring bill', () => {
		const mortgage = { ...electric, payee: 'Mortgage', actualCents: null, expectedCents: 500000 };
		const t = historyText(
			entry({ kind: 'bill.created', actor: null, after: mortgage }),
			names,
			types
		);
		expect(t.title).toBe('Recurring bill added Mortgage');
		expect(t.changes).toEqual(['Expected $5,000', 'Paid by Jordan', 'Split Jordan 50%, Casey 50%']);
	});

	it('bill.deleted reads the record before the change', () => {
		const t = historyText(entry({ kind: 'bill.deleted', before: electric }), names, types);
		expect(t.title).toBe('Casey deleted Electric');
		expect(t.changes).toEqual(['Amount $180', 'Paid by Jordan', 'Split Jordan 50%, Casey 50%']);
	});

	it('bill.updated lists each changed field', () => {
		const t = updated({
			actualCents: 21200,
			expectedCents: 18000,
			payee: 'Power Co',
			billTypeId: 11,
			payerId: 2,
			date: '2026-11-07',
			comment: 'Rate went up',
			portions: [
				{ personId: 1, bp: 6000 },
				{ personId: 2, bp: 4000 }
			]
		});
		expect(t.title).toBe('Casey changed Power Co');
		expect(t.changes).toEqual([
			'Amount $180 to $212',
			'Expected amount set to $180',
			'Payee Electric to Power Co',
			'Type Utilities to Household',
			'Paid by Jordan to Casey',
			'Date Nov 5, 2026 to Nov 7, 2026',
			'Comment set to "Rate went up"',
			'Split Jordan 50%, Casey 50% to Jordan 60%, Casey 40%'
		]);
	});

	it('bill.updated with one change lists only that change', () => {
		expect(updated({ actualCents: 21200 })).toEqual({
			title: 'Casey changed Electric',
			changes: ['Amount $180 to $212']
		});
	});

	it('bill.updated says when a value is removed', () => {
		const t = updated({ actualCents: null, comment: '' }, { ...electric, comment: 'Late' });
		expect(t.changes).toEqual(['Amount $180 removed', 'Comment "Late" removed']);
	});

	it('bill.updated names the month a bill moved to', () => {
		const t = updated({ date: '2026-12-01', month: '2026-12' });
		expect(t.changes).toEqual([
			'Date Nov 5, 2026 to Dec 1, 2026',
			'Month November 2026 to December 2026'
		]);
	});

	it('bill.updated keeps the order of portions out of the comparison', () => {
		const t = updated({
			portions: [
				{ personId: 2, bp: 5000 },
				{ personId: 1, bp: 5000 }
			]
		});
		expect(t.changes).toEqual([]);
	});

	it('bill.updated says a type changed when a type name is unknown', () => {
		expect(updated({ billTypeId: 99 }).changes).toEqual(['Type changed']);
		const noTypes = historyText(
			entry({ kind: 'bill.updated', before: electric, after: { ...electric, billTypeId: 11 } }),
			names
		);
		expect(noTypes.changes).toEqual(['Type changed']);
	});

	it('a person with no name reads Someone', () => {
		const t = updated({ payerId: 42 });
		expect(t.changes).toEqual(['Paid by Jordan to Someone']);
		const actor = historyText(
			entry({ actor: { id: 42, name: '' }, kind: 'bill.created', after: electric }),
			new Map(),
			types
		);
		expect(actor.title).toBe('Someone added Electric');
		expect(actor.changes).toContain('Split Someone 50%, Someone 50%');
	});

	it('the names map wins over the actor record', () => {
		const t = historyText(
			entry({ actor: { id: 1, name: 'Old name' }, kind: 'bill.created', after: electric }),
			names,
			types
		);
		expect(t.title).toBe('Jordan added Electric');
	});

	it('keeps every digit of an amount above 2^31 cents', () => {
		const t = updated({ actualCents: 99_999_999_999 });
		expect(t.changes).toEqual(['Amount $180 to $999,999,999.99']);
		const big = updated(
			{ actualCents: 2_147_483_649 },
			{ ...electric, actualCents: 2_147_483_648 }
		);
		expect(big.changes).toEqual(['Amount $21,474,836.48 to $21,474,836.49']);
	});

	it('an unknown field reads as other details', () => {
		expect(updated({ color: 'blue' }).changes).toEqual(['Other details changed']);
	});

	it('a field that does not change is not listed', () => {
		expect(updated({ id: 7, recurringBillId: null }).changes).toEqual([]);
	});

	it('month.settled lists the recorded transfers', () => {
		const t = historyText(
			entry({
				kind: 'month.settled',
				actor: jordan,
				billId: null,
				after: {
					settledAt: '2026-12-12T14:05:00Z',
					settledBy: 1,
					transfers: [{ fromPersonId: 1, toPersonId: 2, cents: 239400 }]
				}
			}),
			names
		);
		expect(t).toEqual({
			title: 'Jordan settled November 2026',
			changes: ['Jordan paid Casey $2,394']
		});
	});

	it('month.settled with no transfers says nobody owed anything', () => {
		const t = historyText(
			entry({
				kind: 'month.settled',
				actor: jordan,
				billId: null,
				after: { settledAt: '2026-12-12T14:05:00Z', settledBy: 1, transfers: [] }
			}),
			names
		);
		expect(t.changes).toEqual(['Nobody owed anything.']);
	});

	it('month.reopened names the month', () => {
		const t = historyText(
			entry({ kind: 'month.reopened', actor: jordan, billId: null, before: {} }),
			names
		);
		expect(t).toEqual({ title: 'Jordan reopened November 2026', changes: [] });
	});

	it('an unknown kind gives a generic title', () => {
		const t = historyText(
			entry({ kind: 'bill.archived' as HistoryEntry['kind'], after: electric }),
			names
		);
		expect(t).toEqual({ title: 'Casey made a change', changes: [] });
	});

	it('a bill record that is missing or malformed gives a generic title', () => {
		expect(historyText(entry({ kind: 'bill.created', after: null }), names)).toEqual({
			title: 'Casey made a change',
			changes: []
		});
		const odd = historyText(
			entry({
				kind: 'bill.updated',
				before: { payee: 5, portions: 'none', actualCents: 'x' },
				after: { payee: 6, portions: [null], actualCents: 1.5 }
			}),
			names
		);
		expect(odd.title).toBe('Casey made a change');
	});

	it('a month change with no month names a month', () => {
		const t = historyText(
			entry({ kind: 'month.reopened', actor: null, billId: null, month: null }),
			names
		);
		expect(t.title).toBe('Recurring bill reopened a month');
	});
});

describe('billLink', () => {
	it('links a bill change to the month it belongs to', () => {
		const e = entry({ kind: 'bill.updated', before: electric, after: electric });
		expect(billLink(e, new Set())).toEqual({ billId: 7, month: '2026-11' });
	});
	it('uses the month the bill moved to', () => {
		const e = entry({
			kind: 'bill.updated',
			before: electric,
			after: { ...electric, month: '2026-12' }
		});
		expect(billLink(e, new Set())?.month).toBe('2026-12');
	});
	it('links a bill in a settled month, whose page shows it read-only', () => {
		const e = entry({ kind: 'bill.created', after: electric });
		expect(billLink(e, new Set())).toEqual({ billId: 7, month: '2026-11' });
	});
	it('does not link a deleted bill or a month change', () => {
		expect(billLink(entry({ kind: 'bill.deleted', before: electric }), new Set())).toBe(null);
		expect(billLink(entry({ kind: 'bill.created', after: electric }), new Set([7]))).toBe(null);
		expect(billLink(entry({ kind: 'month.settled', billId: null }), new Set())).toBe(null);
	});
	it('links every entry of a bill to the newest month seen for it', () => {
		// Newest first: settling moved the bill from November to December.
		const moved = entry({
			id: 3,
			kind: 'bill.updated',
			before: electric,
			after: { ...electric, month: '2026-12' }
		});
		const edited = entry({ id: 2, kind: 'bill.updated', before: electric, after: electric });
		const created = entry({ id: 1, kind: 'bill.created', after: electric });
		const other = entry({ id: 4, kind: 'bill.created', billId: 8, after: { ...electric, id: 8 } });
		const latest = latestBillMonths([other, moved, edited, created]);
		expect(billLink(edited, new Set(), latest)?.month).toBe('2026-12');
		expect(billLink(created, new Set(), latest)?.month).toBe('2026-12');
		expect(billLink(other, new Set(), latest)?.month).toBe('2026-11');
	});
	it('does not link an entry whose kind is not a string', () => {
		const e = entry({ kind: null as unknown as HistoryEntry['kind'], after: electric });
		expect(billLink(e, new Set())).toBe(null);
		expect(historyText(e, names).title).toBe('Casey made a change');
	});
});

describe('accountHistoryText', () => {
	const at = '2026-12-01T10:00:00Z';
	const entry = (over: Partial<AccountHistoryEntry>): AccountHistoryEntry => ({
		id: 1,
		at,
		viaAi: false,
		action: 'account.created',
		actor: jordan,
		...over
	});
	const text = (
		over: Partial<AccountHistoryEntry>,
		kind: Parameters<typeof accountHistoryText>[2] = 'card'
	) => accountHistoryText(entry(over), names, kind);

	it('describes a manual account with its starting balance owed', () => {
		expect(
			text({
				after: {
					name: 'Store card',
					kind: 'card',
					startingBalanceCents: -128410,
					startingOn: '2026-11-30'
				}
			})
		).toEqual({
			title: 'Jordan added Store card',
			changes: ['Kind Credit card', 'Starting balance -$1,284.10 at the end of Nov 30, 2026']
		});
	});
	it('describes a synced account added by a sync', () => {
		expect(
			text(
				{
					actor: undefined,
					after: { name: 'Everyday', kind: 'checking', bankName: 'Example Bank' }
				},
				'checking'
			)
		).toEqual({
			title: 'Bank sync added Everyday',
			changes: ['Bank Example Bank', 'Kind Checking']
		});
	});
	it('describes names, kinds and hiding', () => {
		expect(
			text({
				action: 'account.renamed',
				before: { displayName: null },
				after: { displayName: 'Bills' }
			})
		).toEqual({ title: 'Jordan renamed the account', changes: ['Name set to "Bills"'] });
		expect(
			text({
				action: 'account.loginlink',
				before: { loginLink: null },
				after: { loginLink: 'https://bank.example/login' }
			})
		).toEqual({
			title: 'Jordan changed the login page',
			changes: ['Login page set to https://bank.example/login']
		});
		expect(
			text({
				action: 'account.kind',
				before: { kind: 'checking', confirmed: false },
				after: { kind: 'card', confirmed: true }
			})
		).toEqual({ title: 'Jordan changed the kind', changes: ['Kind Checking to Credit card'] });
		expect(
			text({
				action: 'account.kind',
				before: { kind: 'card', confirmed: false },
				after: { kind: 'card', confirmed: true }
			}).title
		).toBe('Jordan confirmed the kind');
		expect(text({ action: 'account.hidden', after: { hidden: true } }).title).toBe(
			'Jordan hid the account'
		);
		expect(text({ action: 'account.hidden', after: { hidden: false } }).title).toBe(
			'Jordan showed the account'
		);
	});
	it('names the person a share is for', () => {
		expect(text({ action: 'share.set', after: { personId: 2, rights: 'view' } })).toEqual({
			title: 'Jordan shared the account with Casey',
			changes: ['Rights View']
		});
		expect(
			text({
				action: 'share.set',
				before: { personId: 2, rights: 'view' },
				after: { personId: 2, rights: 'edit' }
			}).changes
		).toEqual(['Rights View to Edit']);
		expect(text({ action: 'share.removed', before: { personId: 9, rights: 'edit' } }).title).toBe(
			'Jordan stopped sharing the account with Someone'
		);
	});
	it('lists changed details field by field', () => {
		expect(
			text({
				action: 'details.set',
				before: { dueDay: 10, rateBp: 2499, minPaymentCents: 2500 },
				after: { dueDay: 12, rateBp: 2499, minPaymentCents: 3500 }
			})
		).toEqual({
			title: 'Jordan changed the details',
			changes: ['Due day 10 to 12', 'Minimum payment $25 to $35']
		});
		expect(text({ action: 'details.set', after: { dueDay: 1, rateBp: 600 } }).changes).toEqual([
			'Due day set to 1',
			'Interest rate set to 6%'
		]);
	});
	it('describes entries with their sign', () => {
		const e = {
			id: 4,
			source: 'manual',
			postedOn: '2026-11-05',
			amountCents: -1250,
			description: 'Lunch'
		};
		expect(text({ action: 'transaction.added', after: e }, 'checking')).toEqual({
			title: 'Jordan added "Lunch"',
			changes: ['Amount -$12.50', 'Date Nov 5, 2026']
		});
		expect(
			text({ action: 'transaction.added', after: { ...e, source: 'expected' } }, 'checking').title
		).toBe('Jordan added the expected "Lunch"');
		expect(
			text(
				{ action: 'transaction.changed', before: e, after: { ...e, amountCents: -1500 } },
				'checking'
			)
		).toEqual({ title: 'Jordan changed "Lunch"', changes: ['Amount -$12.50 to -$15'] });
		expect(text({ action: 'transaction.removed', before: e }, 'checking').title).toBe(
			'Jordan removed "Lunch"'
		);
	});
	it('describes expected repeats and handled expected transactions', () => {
		const e = {
			id: 4,
			source: 'expected',
			postedOn: '2026-08-02',
			amountCents: -120000,
			description: 'Car insurance',
			repeat: 'yearly'
		};
		expect(text({ action: 'transaction.added', after: e }, 'checking').changes).toEqual([
			'Amount -$1,200',
			'Date Aug 2, 2026',
			'Repeats every year'
		]);
		expect(
			text(
				{ action: 'transaction.changed', before: e, after: { ...e, repeat: 'monthly' } },
				'checking'
			).changes
		).toEqual(['Repeat every year to every month']);
		const once = { ...e, repeat: undefined };
		expect(
			text({ action: 'transaction.changed', before: e, after: once }, 'checking').changes
		).toEqual(['Repeat every year removed']);
		expect(
			text({ action: 'expected.handled', before: e, after: { nextOn: '2027-08-02' } }, 'checking')
		).toEqual({
			title: 'Jordan marked the expected "Car insurance" paid another way',
			changes: ['Next date Aug 2, 2027']
		});
		expect(text({ action: 'expected.handled', before: once }, 'checking').changes).toEqual([]);
	});
	it('notes a changed paying account without naming it', () => {
		expect(
			text({
				action: 'details.set',
				before: { dueDay: 10, rateBp: 0 },
				after: { dueDay: 10, rateBp: 0, paidFromAccountId: 7 }
			}).changes
		).toEqual(['Paying account changed']);
	});
	it('describes links by kind', () => {
		expect(
			text({ action: 'link', after: { kind: 'bill', transactionId: 4, automatic: false } }).title
		).toBe('Jordan linked a transaction to a bill');
		expect(
			text({ action: 'link', after: { kind: 'payment', transactionId: 4, automatic: true } })
		).toEqual({ title: 'Jordan linked a payment', changes: ['Automatic'] });
		expect(text({ action: 'unlink', before: { kind: 'transfer', transactionId: 4 } }).title).toBe(
			'Jordan unlinked a transfer'
		);
	});
	it('describes matches to expected transactions and their answers', () => {
		const insurance = {
			id: 9,
			source: 'expected',
			postedOn: '2026-08-02',
			amountCents: -120000,
			description: 'Car insurance',
			repeat: 'yearly'
		};
		const matched = { transactionId: 4, nextOn: '2027-08-02' };
		expect(
			text({ action: 'expected.matched', actor: undefined, before: insurance, after: matched })
				.title
		).toBe('myFi linked the expected "Car insurance" to a transaction');
		expect(text({ action: 'expected.matched', before: insurance, after: matched }).title).toBe(
			'Jordan linked the expected "Car insurance" to a transaction'
		);
		expect(
			text({ action: 'unlink', before: { kind: 'expected', transactionId: 4, automatic: true } })
		).toEqual({ title: 'Jordan undid a link to an expected transaction', changes: ['Automatic'] });
		const payday = { name: 'Salary', payOn: '2026-12-20', amountCents: 250000 };
		expect(
			text({
				action: 'pay.matched',
				actor: undefined,
				before: payday,
				after: { transactionId: 4 }
			}).title
		).toBe('myFi linked a deposit to pay "Salary" of Dec 20, 2026');
		expect(text({ action: 'pay.missed', after: payday }).title).toBe(
			'Jordan said pay "Salary" of Dec 20, 2026 is not coming'
		);
		expect(text({ action: 'unlink', before: { kind: 'pay', transactionId: 4 } }).title).toBe(
			'Jordan undid a link between a deposit and pay'
		);
		expect(text({ action: 'match.acknowledged', after: { transactionId: 4 } }, 'checking')).toEqual(
			{ title: 'Jordan acknowledged a different amount', changes: [] }
		);
		expect(
			text(
				{
					action: 'match.amount',
					before: { transactionId: 4, expectedId: 9, amountCents: -120000 },
					after: { transactionId: 4, expectedId: 9, answer: 'changed', amountCents: -128400 }
				},
				'checking'
			)
		).toEqual({
			title: 'Jordan changed the expected amount',
			changes: ['Expected amount -$1,200 to -$1,284']
		});
		expect(
			text(
				{
					action: 'match.amount',
					before: { transactionId: 4, expectedId: 9, amountCents: -120000 },
					after: { transactionId: 4, expectedId: 9, answer: 'kept', amountCents: -120000 }
				},
				'checking'
			)
		).toEqual({ title: 'Jordan kept the expected amount', changes: ['Expected amount -$1,200'] });
		expect(
			text({
				action: 'match.note',
				before: { transactionId: 4 },
				after: { transactionId: 4, note: 'The rate went up.' }
			})
		).toEqual({ title: 'Jordan added a note to a link', changes: ['Note "The rate went up."'] });
		expect(
			text({
				action: 'match.note',
				before: { transactionId: 4, note: 'The rate went up.' },
				after: { transactionId: 4, note: 'New driver.' }
			})
		).toEqual({
			title: 'Jordan changed the note on a link',
			changes: ['Note "The rate went up." to "New driver."']
		});
		expect(
			text({
				action: 'match.note',
				before: { transactionId: 4, note: 'New driver.' },
				after: { transactionId: 4 }
			})
		).toEqual({ title: 'Jordan removed the note on a link', changes: [] });
	});
	it('reads a match answer of an unknown shape as a change', () => {
		expect(text({ action: 'match.amount', after: { answer: 'maybe' } }).title).toBe(
			'Jordan made a change'
		);
		expect(text({ action: 'match.note', after: { transactionId: 4 } }).title).toBe(
			'Jordan made a change'
		);
	});
	it('describes confirmed balances, plans and handled payments', () => {
		expect(
			text({ action: 'balance.confirmed', after: { onDay: '2026-12-10', balanceCents: -50000 } })
		).toEqual({
			title: 'Jordan confirmed the balance',
			changes: ['-$500 on Dec 10, 2026']
		});
		expect(
			text({ action: 'planned.set', after: { dueOn: '2026-12-10', amountCents: 20000 } })
		).toEqual({
			title: 'Jordan planned a payment due Dec 10, 2026',
			changes: ['Amount set to $200']
		});
		expect(
			text({ action: 'planned.removed', before: { dueOn: '2026-12-10', amountCents: 20000 } }).title
		).toBe('Jordan removed the planned payment due Dec 10, 2026');
		expect(text({ action: 'due.handled', after: { dueOn: '2026-11-10' } }).title).toBe(
			'Jordan marked the payment due Nov 10, 2026 paid another way'
		);
		expect(
			text({ action: 'due.handled', after: { dueOn: '2026-11-10', payoff: true, promotionId: 3 } })
				.title
		).toBe('Jordan marked the payoff due Nov 10, 2026 paid another way');
		expect(
			text({
				action: 'promotion.added',
				after: {
					id: 3,
					name: 'Sofa',
					purchaseOn: '2026-10-01',
					endOn: '2027-10-01',
					paymentCents: 5000,
					postPromoRateBp: 2699,
					balanceCents: -60000
				}
			})
		).toEqual({
			title: 'Jordan added the promotion Sofa',
			changes: ['-$600', 'Ends Oct 1, 2027', 'Payment $50']
		});
	});
	it('reads anything unexpected as a change and never throws', () => {
		expect(text({ action: 'something.new' })).toEqual({
			title: 'Jordan made a change',
			changes: []
		});
		expect(text({ action: 'account.renamed', after: 'nonsense' as never }).title).toBe(
			'Jordan renamed the account'
		);
		expect(text({ action: 'link', after: null as never })).toEqual({
			title: 'Jordan made a change',
			changes: []
		});
	});
});

describe('historyNames', () => {
	it('takes people first, then actors the people lack', () => {
		const m = historyNames(
			[{ id: 1, name: 'Jordan' }],
			[{ actor: { id: 1, name: 'Old name' } }, { actor: { id: 2, name: 'Casey' } }, {}]
		);
		expect([...m]).toEqual([
			[1, 'Jordan'],
			[2, 'Casey']
		]);
	});
});

describe('historyText for group records', () => {
	const run = (over: Partial<HistoryEntry>) =>
		historyText(entry({ billId: null, month: null, ...over }), names, types);
	const split = [
		{ personId: 1, bp: 6000 },
		{ personId: 2, bp: 4000 }
	];
	const recurring = {
		id: 4,
		billTypeId: 10,
		payee: 'Mortgage',
		payerId: 1,
		expectedCents: 150000,
		dayOfMonth: 1,
		startMonth: '2026-12',
		stopped: false
	};

	it('marks an AI change with (AI) after the name', () => {
		const t = run({
			actor: jordan,
			viaAi: true,
			kind: 'group.renamed',
			before: { name: 'House' },
			after: { name: 'Home' }
		});
		expect(t.title).toBe('Jordan (AI) renamed the group from House to Home');
	});

	it('leaves a person change unmarked', () => {
		const t = run({
			actor: jordan,
			kind: 'group.renamed',
			before: { name: 'House' },
			after: { name: 'Home' }
		});
		expect(t.title).toBe('Jordan renamed the group from House to Home');
	});

	it('describes a created group', () => {
		expect(run({ actor: jordan, kind: 'group.created', after: { name: 'Home' } }).title).toBe(
			'Jordan created the group Home'
		);
	});

	it('describes members added and removed', () => {
		const m = { personId: 3, name: 'Riley' };
		expect(run({ kind: 'member.added', after: m }).title).toBe('Casey added Riley to the group');
		expect(run({ kind: 'member.removed', before: m }).title).toBe(
			'Casey removed Riley from the group'
		);
	});

	it('describes a created bill type with its split', () => {
		const t = run({
			kind: 'billtype.created',
			after: { id: 12, name: 'Pets', portions: split, archived: false }
		});
		expect(t.title).toBe('Casey added the bill type Pets');
		expect(t.changes).toEqual(['Default split set to Jordan 60%, Casey 40%']);
	});

	it('describes a changed bill type by what changed', () => {
		const before = { id: 12, name: 'Pets', portions: split, archived: false };
		const t = run({
			kind: 'billtype.updated',
			before,
			after: {
				...before,
				name: 'Animals',
				portions: [
					{ personId: 1, bp: 5000 },
					{ personId: 2, bp: 5000 }
				]
			}
		});
		expect(t.title).toBe('Casey changed the bill type Animals');
		expect(t.changes).toEqual([
			'Name "Pets" to "Animals"',
			'Default split Jordan 60%, Casey 40% to Jordan 50%, Casey 50%'
		]);
	});

	it('describes an archived bill type', () => {
		const before = { id: 12, name: 'Pets', portions: split, archived: false };
		const t = run({ kind: 'billtype.archived', before, after: { ...before, archived: true } });
		expect(t.title).toBe('Casey archived the bill type Pets');
	});

	it('describes a created recurring bill with its money formatted', () => {
		const t = run({ kind: 'recurring.created', after: recurring });
		expect(t.title).toBe('Casey added the recurring bill Mortgage');
		expect(t.changes).toEqual([
			'Expected amount set to $1,500',
			'Paid by set to Jordan',
			'Day of the month set to 1',
			'Starts set to December 2026'
		]);
	});

	it('describes a changed recurring bill', () => {
		const t = run({
			kind: 'recurring.updated',
			before: recurring,
			after: { ...recurring, expectedCents: 152550, payerId: 2 }
		});
		expect(t.title).toBe('Casey changed the recurring bill Mortgage');
		expect(t.changes).toEqual(['Expected amount $1,500 to $1,525.50', 'Paid by Jordan to Casey']);
	});

	it('describes a stopped recurring bill', () => {
		const t = run({
			kind: 'recurring.stopped',
			before: recurring,
			after: { ...recurring, stopped: true }
		});
		expect(t.title).toBe('Casey stopped the recurring bill Mortgage');
	});

	it('describes auto-confirm for a recurring bill', () => {
		const on = { on: true, recurringBillId: 4, payee: 'Mortgage' };
		expect(run({ kind: 'autoconfirm.set', before: { ...on, on: false }, after: on }).title).toBe(
			'Casey turned auto-confirm on for Mortgage'
		);
		expect(run({ kind: 'autoconfirm.set', before: on, after: { ...on, on: false } }).title).toBe(
			'Casey turned auto-confirm off for Mortgage'
		);
	});

	it('reads a record it cannot use as a generic change', () => {
		expect(run({ kind: 'group.renamed', before: null, after: null }).title).toBe(
			'Casey made a change'
		);
		expect(run({ kind: 'recurring.created', after: { payee: 7 } }).title).toBe(
			'Casey made a change'
		);
	});
});

describe('accountHistoryText for the newer records', () => {
	const entry = (over: Partial<AccountHistoryEntry>): AccountHistoryEntry => ({
		id: 1,
		at: '2026-12-01T10:00:00Z',
		viaAi: false,
		action: 'autoconfirm.set',
		actor: jordan,
		...over
	});
	const text = (over: Partial<AccountHistoryEntry>) =>
		accountHistoryText(entry(over), names, 'checking');

	it('marks an AI change with (AI) after the name', () => {
		const t = text({ viaAi: true, after: { on: true } });
		expect(t.title).toBe('Jordan (AI) turned auto-confirm on');
	});

	it('does not mark a bank sync change', () => {
		const t = text({ actor: undefined, viaAi: false, action: 'nothing.known' });
		expect(t.title).toBe('Bank sync made a change');
	});

	it('describes auto-confirm on and off', () => {
		expect(text({ after: { on: true } }).title).toBe('Jordan turned auto-confirm on');
		expect(text({ after: { on: false } }).title).toBe('Jordan turned auto-confirm off');
	});

	it('names the transaction of a comment and a rejected suggestion, never a comment text', () => {
		const rec = { transactionId: 5, description: 'Electric' };
		expect(text({ action: 'comment.added', after: rec }).title).toBe(
			'Jordan commented on "Electric"'
		);
		expect(text({ action: 'suggestion.rejected', after: rec }).title).toBe(
			'Jordan rejected the suggested link for "Electric"'
		);
	});

	it('describes finance days set and cleared', () => {
		const set = (days: number[]) =>
			text({ action: 'financedays.set', before: { days: [] }, after: { days } }).title;
		expect(set([1])).toBe('Jordan set the finance days to 1');
		expect(set([1, 15])).toBe('Jordan set the finance days to 1 and 15');
		expect(set([1, 10, 20])).toBe('Jordan set the finance days to 1, 10 and 20');
		expect(set([])).toBe('Jordan cleared the finance days');
	});

	it('describes AI access switches', () => {
		const set = (before: Record<string, unknown>, after: Record<string, unknown>) =>
			text({ action: 'aiaccess.set', before, after });
		expect(set({ access: false, changes: false }, { access: true, changes: false })).toEqual({
			title: 'Jordan turned AI access on',
			changes: []
		});
		expect(set({ access: true, changes: false }, { access: true, changes: true }).title).toBe(
			'Jordan allowed changes by the AI'
		);
		expect(set({ access: false, changes: false }, { access: true, changes: true })).toEqual({
			title: 'Jordan turned AI access on',
			changes: ['Allowed changes by the AI']
		});
		expect(set({ access: true, changes: true }, { access: false, changes: true }).title).toBe(
			'Jordan turned AI access off'
		);
	});

	it('reads a malformed record as a generic change', () => {
		expect(text({ action: 'financedays.set', after: { days: 'x' } }).title).toBe(
			'Jordan made a change'
		);
		expect(text({ action: 'aiaccess.set', after: {} }).title).toBe('Jordan made a change');
	});
});

describe('accountHistoryText for budget panel records', () => {
	const entry = (over: Partial<AccountHistoryEntry>): AccountHistoryEntry => ({
		id: 1,
		at: '2026-12-01T10:00:00Z',
		viaAi: false,
		action: 'budget.amount',
		actor: jordan,
		...over
	});
	// The reader sees Everyday and Savings; account 9 is someone else's.
	const accounts = new Map([
		[10, 'Everyday'],
		[11, 'Savings']
	]);
	const text = (over: Partial<AccountHistoryEntry>) =>
		accountHistoryText(entry(over), names, 'checking', 'USD', accounts);
	const salary = {
		id: 4,
		accountId: 10,
		name: 'Salary',
		amountCents: 250000,
		schedule: 'semimonthly',
		day1: 1,
		day2: 15,
		startOn: '2026-11-01'
	};

	it.each([
		{
			action: 'budget.amount',
			before: undefined,
			after: { amountCents: 50000, fromOn: '2026-11-01' },
			title: 'Jordan changed the Spending Budget',
			changes: ['Spending Budget set to $500', 'From Nov 1, 2026']
		},
		{
			action: 'budget.amount',
			before: { amountCents: 50000 },
			after: { amountCents: 0, fromOn: '2026-12-01' },
			title: 'Jordan changed the Spending Budget',
			changes: ['Spending Budget $500 to $0', 'From Dec 1, 2026']
		},
		{
			action: 'budget.default',
			before: { defaultAccountId: null },
			after: { defaultAccountId: 10 },
			title: 'Jordan changed the default paying account',
			changes: ['Default paying account set to Everyday']
		},
		{
			action: 'budget.default',
			before: { defaultAccountId: 10 },
			after: { defaultAccountId: 11 },
			title: 'Jordan changed the default paying account',
			changes: ['Default paying account Everyday to Savings']
		},
		{
			action: 'budget.default',
			before: { defaultAccountId: 9 },
			after: { defaultAccountId: null },
			title: 'Jordan changed the default paying account',
			changes: ['Default paying account another account removed']
		},
		{
			action: 'pay.added',
			before: undefined,
			after: salary,
			title: 'Jordan added pay "Salary"',
			changes: [
				'Each payment $2,500',
				'On the 1st and 15th from Nov 1, 2026',
				'Arrives in Everyday'
			]
		},
		{
			action: 'pay.updated',
			before: salary,
			after: { ...salary, amountCents: 260000, stoppedOn: '2027-01-01', accountId: 11 },
			title: 'Jordan changed pay "Salary"',
			changes: [
				'Each payment $2,500 to $2,600',
				'Schedule On the 1st and 15th from Nov 1, 2026 to On the 1st and 15th from Nov 1, 2026, until Jan 1, 2027',
				'Arrives in Everyday to Savings'
			]
		},
		{
			action: 'pay.updated',
			before: salary,
			after: { ...salary, name: 'Wages' },
			title: 'Jordan changed pay "Wages"',
			changes: ['Name "Salary" to "Wages"']
		},
		{
			action: 'pay.removed',
			before: salary,
			after: undefined,
			title: 'Jordan removed pay "Salary"',
			changes: []
		},
		{
			action: 'recurring.paidfrom',
			before: undefined,
			after: { recurringBillId: 7, accountId: 10 },
			title: 'Jordan chose the account a recurring bill is paid from',
			changes: ['Paid from set to Everyday']
		},
		{
			action: 'recurring.paidfrom',
			before: { recurringBillId: 7, accountId: 10 },
			after: { recurringBillId: 7, accountId: 9 },
			title: 'Jordan chose the account a recurring bill is paid from',
			changes: ['Paid from Everyday to another account']
		},
		{
			action: 'recurring.paidfrom',
			before: { recurringBillId: null, accountId: 11 },
			after: undefined,
			title: 'Jordan chose the account a recurring bill is paid from',
			changes: ['Paid from Savings removed']
		}
	])('$action: $title, $changes', ({ action, before, after, title, changes }) => {
		expect(text({ action, before, after })).toEqual({ title, changes });
	});

	it('marks an AI change and names nobody it cannot', () => {
		expect(
			text({ viaAi: true, before: undefined, after: { amountCents: 100, fromOn: '2026-11-01' } })
				.title
		).toBe('Jordan (AI) changed the Spending Budget');
		expect(
			accountHistoryText(
				entry({ action: 'budget.default', after: { defaultAccountId: 10 } }),
				names,
				'checking'
			).changes
		).toEqual(['Default paying account set to another account']);
	});

	it('reads a malformed record as a generic change', () => {
		for (const [action, before, after] of [
			['budget.amount', undefined, { amountCents: 'x' }],
			['budget.default', undefined, { other: 1 }],
			['pay.added', undefined, { name: 'Salary' }],
			['pay.updated', salary, undefined],
			['pay.removed', undefined, undefined],
			['recurring.paidfrom', undefined, undefined]
		] as const) {
			expect(text({ action, before, after }).title).toBe('Jordan made a change');
		}
	});
});

describe('accountHistoryText for savings', () => {
	const entry = (over: Partial<AccountHistoryEntry>): AccountHistoryEntry => ({
		id: 1,
		at: '2026-12-01T10:00:00Z',
		viaAi: false,
		action: 'rate.set',
		actor: jordan,
		...over
	});
	const text = (over: Partial<AccountHistoryEntry>) =>
		accountHistoryText(entry(over), names, 'savings');

	it('describes a rate set and replaced', () => {
		expect(text({ after: { fromOn: '2026-09-01', rateBp: 410 } })).toEqual({
			title: 'Jordan set the rate to 4.10% from Sep 1, 2026',
			changes: []
		});
		expect(
			text({
				before: { fromOn: '2026-09-01', rateBp: 435 },
				after: { fromOn: '2026-09-01', rateBp: 410 }
			})
		).toEqual({
			title: 'Jordan set the rate to 4.10% from Sep 1, 2026',
			changes: ['Rate 4.35% to 4.10%']
		});
	});

	it('describes a rate removed', () => {
		expect(
			text({ action: 'rate.removed', before: { fromOn: '2026-09-01', rateBp: 410 } }).title
		).toBe('Jordan removed the rate of 4.10% from Sep 1, 2026');
	});

	it('describes the interest pick picked, changed and cleared', () => {
		expect(
			text({
				action: 'interest.picked',
				after: {
					description: 'INTEREST PAID 11/30',
					transactionId: 9,
					postedOn: '2026-11-30',
					amountCents: 6210
				}
			})
		).toEqual({ title: 'Jordan picked the interest payment "INTEREST PAID 11/30"', changes: [] });
		expect(
			text({
				action: 'interest.picked',
				before: { description: 'INT EARNED' },
				after: { description: 'INTEREST PAID 11/30' }
			}).changes
		).toEqual(['Interest payment "INT EARNED" to "INTEREST PAID 11/30"']);
		expect(
			text({ action: 'interest.cleared', before: { description: 'INTEREST PAID 11/30' } }).title
		).toBe('Jordan cleared the interest payment "INTEREST PAID 11/30"');
	});

	it('describes marks, either way, and a mark cleared', () => {
		const mark = {
			transactionId: 12,
			postedOn: '2026-11-03',
			amountCents: 50000,
			description: 'Transfer from checking'
		};
		expect(text({ action: 'interest.marked', after: { ...mark, interest: false } })).toEqual({
			title: 'Jordan marked a $500.00 transaction as not interest',
			changes: ['"Transfer from checking" on Nov 3, 2026']
		});
		expect(text({ action: 'interest.marked', after: { ...mark, interest: true } }).title).toBe(
			'Jordan marked a $500.00 transaction as interest'
		);
		expect(text({ action: 'interest.unmarked', before: { ...mark, interest: true } }).title).toBe(
			'Jordan cleared the interest mark on a $500.00 transaction'
		);
	});

	it('marks an AI change', () => {
		expect(text({ viaAi: true, after: { fromOn: '2026-09-01', rateBp: 410 } }).title).toBe(
			'Jordan (AI) set the rate to 4.10% from Sep 1, 2026'
		);
	});

	it('notes the savings rate and pick dropped by a kind change', () => {
		expect(
			text({
				action: 'account.kind',
				before: {
					kind: 'savings',
					savingsRates: [{ fromOn: '2026-09-01', rateBp: 410 }]
				},
				after: { kind: 'checking' }
			}).changes
		).toEqual(['Kind Savings to Checking', 'Details that no longer apply removed']);
	});

	it('reads a malformed record as a generic change', () => {
		for (const [action, before, after] of [
			['rate.set', undefined, { rateBp: 410 }],
			['rate.set', undefined, { fromOn: '2026-09-01', rateBp: 'x' }],
			['rate.removed', undefined, undefined],
			['interest.picked', undefined, { description: '' }],
			['interest.cleared', undefined, undefined],
			['interest.marked', undefined, { amountCents: 100 }],
			['interest.unmarked', undefined, undefined]
		] as const) {
			expect(text({ action, before, after }).title).toBe('Jordan made a change');
		}
	});
});
