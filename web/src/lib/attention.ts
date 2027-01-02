// What waits for the person, from the server's attention list: the words,
// the button and the place that opens for each kind, and how the alerts and
// the warnings are counted. Links to accept or reject are suggestions; they
// count as warnings.

import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';
import { formatMoney } from './money.ts';
import { duePromptText } from './promoPlan.ts';
import { depositSuggestionText } from './savingsDeposit.ts';

type Attention = components['schemas']['Attention'];

/** The items of each level, each in the server's order. */
export function byLevel<T extends { level: string }>(items: T[]): { alerts: T[]; warnings: T[] } {
	return {
		alerts: items.filter((i) => i.level === 'alert'),
		warnings: items.filter((i) => i.level !== 'alert')
	};
}

/** "1 warning", "3 warnings", "No warnings". */
export function warningsText(n: number): string {
	if (n === 0) return 'No warnings';
	return n === 1 ? '1 warning' : `${n} warnings`;
}

/** "1 predicted balance to confirm", "3 predicted balances to confirm". */
export function predictionsText(n: number): string {
	return `${n} predicted ${n === 1 ? 'balance' : 'balances'} to confirm`;
}

/**
 * An item's sentence and the small facts under it. Promotions, the shortfall
 * and rate warnings have their own words with tags in AttentionItem.
 */
export function attentionWords(a: Attention): { text: string; facts?: string[] } {
	const money = (cents = 0) => formatMoney(cents, a.currency ?? 'USD');
	const amount = money(a.amountCents);
	const on = a.on ? formatDate(a.on) : '';
	switch (a.kind) {
		case 'due': {
			const text = duePromptText({
				dueOn: a.on ?? '',
				overdue: a.level === 'alert',
				overdueSince: a.overdueSince,
				payoff: !!a.payoff
			});
			return { text, facts: [...(a.name ? [a.name] : []), `${amount} left to pay`] };
		}
		case 'difference':
			return {
				text: `${a.name} was ${amount}, not ${money(a.expectedCents)} as expected`,
				facts: [on]
			};
		case 'predictions':
			return { text: predictionsText(a.count ?? 0) };
		case 'details':
			return { text: "Add this account's details" };
		case 'kind':
			return { text: "Check this account's kind" };
		case 'latePay':
			return { text: `${a.name} of ${on} has not arrived`, facts: [amount] };
		case 'bill':
			return { text: `${a.name} is overdue`, facts: [`Due ${on}`, `${amount} left to pay`] };
		case 'link':
			return { text: a.message, facts: [a.name ?? '', on, amount].filter(Boolean) };
		case 'depositRaise':
		case 'depositCorrect':
			return { text: depositSuggestionText(a) };
		default:
			return { text: a.message };
	}
}

/** An item's button: what the person does where it opens. */
export function attentionAction(a: Pick<Attention, 'kind'>): string {
	switch (a.kind) {
		case 'kind':
			return 'Check';
		case 'details':
			return 'Add details';
		case 'due':
		case 'difference':
		case 'predictions':
		case 'latePay':
		case 'link':
		case 'bill':
			return 'Review';
		case 'depositRaise':
		case 'depositCorrect':
			return 'Accept';
		default:
			return 'Open';
	}
}
