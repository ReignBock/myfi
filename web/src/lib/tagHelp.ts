// What a tag means, shown when a person hovers, focuses or taps it. General
// words, the same on every screen. A tag word without an entry has no tip.
// Account tags (overview.ts Tag) carry names ("Shared by Casey", a bank), so
// their words come by tone.

import type { HelpPart } from './account';
import type { TagTone } from './overview';

const estimate = 'myFi worked out this amount. It is not final and can change.';

const byWord: Record<string, string> = {
	Automatic:
		'myFi made this link on its own, because the transaction fit. You can undo it from the transaction.',
	Expected:
		'An amount you expect on this date. It has not happened yet, so the balance does not include it. The finance day screen plans for it.',
	Pending: 'The bank has not posted this transaction yet. Its amount can still change.',
	Interest: 'This transaction counts as interest earned on the account.',
	Estimate: estimate,
	'From the lender': 'Your lender gave this amount. myFi did not work it out.',
	'Access removed': 'This person is signed out and cannot sign in. Their bills and history stay.'
};

const byTone: Record<TagTone, string> = {
	kind: 'The kind of account. myFi shows the figures that fit it.',
	bank: 'The bank myFi syncs this account from.',
	synced: "myFi reads this account's balance and transactions from the bank.",
	manual: 'myFi does not sync this account. Its transactions are added manually.',
	shared: 'Another person owns this account and shared it with you.',
	currency: 'This account is in another currency, so it counts in no total.',
	hidden: 'Only you see this account, and it counts in no total.',
	estimate
};

/** The tip for a tag word, or null when the word has none. */
export function tagHelp(tag: string): HelpPart[] | null {
	const text = byWord[tag.trim()];
	return text ? [{ text }] : null;
}

/** The tip for an account tag, by its tone. */
export function toneHelp(tone: TagTone): HelpPart[] {
	return [{ text: byTone[tone] }];
}
