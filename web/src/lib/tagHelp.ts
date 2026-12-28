// What a tag means, shown when a person hovers, focuses or taps it. General
// words, the same on every screen. A tag word without an entry has no tip.
// Account tags (overview.ts Tag) carry names ("Shared by Casey", a bank), so
// their words come by tone.

import type { HelpPart } from './account';
import type { components } from './api/schema.d.ts';
import type { TagTone } from './overview';

const estimate = 'myFi worked out this amount. It is not final and can change.';

const byWord: Record<string, string> = {
	Automatic:
		'myFi made this link on its own, because the transaction fit. You can undo it from the transaction.',
	Expected:
		'An amount you expect on this date. It has not happened yet, so the balance does not include it.',
	Pending: 'The bank has not posted this transaction yet. Its amount can still change.',
	Interest: 'This transaction counts as interest earned on the account.',
	Promotion: 'This charge is a 0% promotional purchase. Its payoff plan is on the Promotions tab.',
	Estimate: estimate,
	Overdue:
		'The due date has passed, and the payments linked to it do not add up to the amount. Link the payment, or choose Paid another way.',
	'Not paid yet':
		'No payment counts toward this amount. One counts once its transaction is linked.',
	'Part paid': 'The payments linked so far. The rest of the amount is still to pay.',
	Covered: 'The payments linked to this amount add up to all of it.',
	AI: 'An AI app connected to myFi made this change for the person named.',
	'Access removed': 'This person is signed out and cannot sign in. Their bills and history stay.'
};

const byTone: Record<TagTone, string> = {
	kind: 'The kind of account. myFi shows the figures that fit it.',
	bank: 'The bank myFi syncs this account from.',
	synced: "myFi reads this account's balance and transactions from the bank.",
	manual: 'myFi does not sync this account. Its transactions are added manually.',
	shared: 'Another person owns this account and shared it with you.',
	currency: 'This account is in another currency, so it counts in no total.',
	past: 'A finance day that is over. Nothing on it can be changed.',
	current: 'The finance day you are in now.',
	upcoming:
		'Your next finance day. It shows what you can expect. You can make changes once it arrives.',
	hidden: 'Only you see this account, and it counts in no total.',
	estimate
};

/** The tip for a tag word, or null when the word has none. */
export function tagHelp(tag: string): HelpPart[] | null {
	const text = byWord[tag.trim()];
	return text ? [{ text }] : null;
}

// A link's kind tag on the transaction's line: Bill, Split, Payment, Transfer, or
// Planned for a transaction linked to an expected transaction.
const byLink: Record<components['schemas']['LinkSummary']['kind'], string> = {
	bill: 'This transaction pays a bill. The bill takes its amount.',
	split: 'A group splits this transaction. It counts in a month of the group.',
	payment: 'This transaction pays a card, loan or promotion. It counts toward the amount due.',
	transfer: 'This transaction and one on another account are the same money, moved between them.',
	expected:
		'This transaction was planned: it is linked to an expected transaction. myFi compares what was paid with what you expected.',
	pay: 'This deposit is pay you set up on the finance day screen. It counts toward the finance day of its pay date.'
};

/** The tip for a link's kind tag. */
export function linkHelp(kind: components['schemas']['LinkSummary']['kind']): HelpPart[] {
	return [{ text: byLink[kind] }];
}

/** The tip for an account tag, by its tone. */
export function toneHelp(tone: TagTone): HelpPart[] {
	return [{ text: byTone[tone] }];
}
