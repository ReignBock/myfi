// A 0% promotion's payoff plan and its warning: the words the Overview and
// the account screen show, and the form for its payoff settings. The server
// works out every amount; the page only shows them.

import type { components } from './api/schema';
import { parsePayoffDays } from './account.ts';
import { centsToInput } from './billForm.ts';
import { exactDollars } from './expectedMatch.ts';
import { formatBp, formatCents, parseDollars, parsePercent } from './money.ts';
import { formatDate } from './dates.svelte.ts';

type Attention = components['schemas']['Attention'];
type PromoPlan = components['schemas']['PromoPlan'];
type Promotion = components['schemas']['Promotion'];
type PromotionUpdate = components['schemas']['PromotionUpdate'];
type PromotionInput = components['schemas']['PromotionInput'];

type Warning = Pick<
	Attention,
	| 'amountCents'
	| 'amountUnknown'
	| 'payoffOn'
	| 'endOn'
	| 'backInterestCents'
	| 'backInterestFromLender'
	| 'ended'
	| 'savingsChecked'
	| 'savingsShortCents'
>;

function backInterestWords(cents: number, fromLender: boolean | undefined): string {
	return fromLender ? `from the lender: ${exactDollars(cents)}` : `is about ${exactDollars(cents)}`;
}

/**
 * Whether savings cover the payoff, from the coverage check (plan decision
 * S16), or nothing when it did not check this payoff. The check measures the
 * payoff amount. That is the amount the warning shows with payoff days, and
 * once the promotion has ended; then "it" names it. Without payoff days the
 * warning shows today's balance, while the check measures the balance
 * predicted for the end date, so the note names that.
 */
function savingsNote(w: Warning, end: string): string {
	if (!w.savingsChecked) return '';
	const what = w.payoffOn != null || w.ended ? 'it' : `the balance predicted for ${end}`;
	const short = w.savingsShortCents ?? 0;
	return short > 0
		? ` Savings are ${exactDollars(short)} short of ${what}.`
		: ` Savings cover ${what}.`;
}

/**
 * A promotion warning in words: what to pay and by when, whether savings
 * cover it, and the back-interest if a balance is left at the end. Once the
 * payoff date has passed (today is after it), the end date is the cutoff.
 * Once the promotion has ended, that it ended with a balance left.
 */
export function warningText(w: Warning, today?: string): string {
	const end = w.endOn ? formatDate(w.endOn) : '';
	const back = w.backInterestCents;
	const note = savingsNote(w, end);
	if (w.ended) {
		const left = w.amountUnknown
			? `Ended ${end} with a balance left.`
			: `Ended ${end} with ${exactDollars(w.amountCents ?? 0)} left.${note}`;
		if (back == null) return left;
		return `${left} Back-interest ${backInterestWords(back, w.backInterestFromLender)}.`;
	}
	const passed = w.payoffOn != null && today != null && w.payoffOn < today;
	const by = formatDate((passed ? w.endOn : w.payoffOn) ?? w.endOn ?? '');
	const what = w.amountUnknown ? 'the balance' : exactDollars(w.amountCents ?? 0);
	const pay = `${passed ? 'The payoff date passed. ' : ''}Pay off ${what} by ${by}.${w.amountUnknown ? '' : note}`;
	if (back == null) return pay;
	return `${pay} If a balance is left on ${end}, back-interest ${backInterestWords(back, w.backInterestFromLender)}.`;
}

/** Calendar days from one ISO day to another. */
export function daysBetween(from: string, to: string): number {
	const utc = (d: string) => {
		const [y, m, day] = d.split('-').map(Number) as [number, number, number];
		return Date.UTC(y, m - 1, day);
	};
	return Math.round((utc(to) - utc(from)) / 86_400_000);
}

export type PlanRow = {
	label: string;
	value: string;
	tag?: 'Estimate' | 'From the lender';
};

function daysLeft(p: PromoPlan, today: string): string {
	if (p.ended) return 'Ended';
	const n = daysBetween(today, p.endOn);
	if (n <= 0) return 'Ends today';
	return n === 1 ? '1 day' : `${n} days`;
}

function amountRow(label: string, cents: number, unknown: boolean, predicted: boolean): PlanRow {
	if (unknown) return { label, value: 'Unknown' };
	const row: PlanRow = { label, value: exactDollars(cents) };
	if (predicted) row.tag = 'Estimate';
	return row;
}

/**
 * The plan card's rows: the end date, the days left, the payoff date, the
 * amount to pay off then, what is owed today, and the back-interest. Each
 * estimate carries its tag. Without payoff days there is no payoff amount:
 * the warning names what is owed today.
 */
export function planRows(p: PromoPlan, today: string): PlanRow[] {
	const by =
		p.payoffOn != null
			? `${formatDate(p.payoffOn)}, ${p.payoffDays} days before the end`
			: `${formatDate(p.endOn)}, the end date`;
	let payoff: PlanRow;
	if (p.payoffOn == null) payoff = { label: 'Payoff amount', value: 'No payoff date set' };
	else if (p.payoffPaid) payoff = { label: 'Payoff amount', value: 'Paid' };
	else if (!p.amountUnknown && p.remainingCents === 0)
		payoff = { label: 'Payoff amount', value: 'None: nothing is owed' };
	else if (!p.amountUnknown && p.payoffCents === 0)
		payoff = { label: 'Payoff amount', value: 'None: the payments clear it' };
	else payoff = amountRow('Payoff amount', p.payoffCents, p.amountUnknown, p.payoffPredicted);
	const back: PlanRow =
		p.backInterestCents == null
			? { label: 'Back-interest', value: 'Add the purchase amount to see it' }
			: {
					label: 'Back-interest',
					value: exactDollars(p.backInterestCents),
					tag: p.backInterestFromLender ? 'From the lender' : 'Estimate'
				};
	return [
		{ label: 'Ends', value: formatDate(p.endOn) },
		{ label: 'Days left', value: daysLeft(p, today) },
		{ label: 'Pay off by', value: by },
		payoff,
		amountRow('Owed today', p.remainingCents, p.amountUnknown, p.remainingPredicted),
		back
	];
}

/**
 * When an amount due falls: "Due Nov 1, 2026", or "Payoff due Nov 1, 2026" for a
 * promotion's payoff, "Laptop payoff due Nov 1, 2026" for a promotion inside a
 * card. A past one that is not paid "was due".
 */
export function dueWhen(
	d: { dueOn: string; payoff: boolean; promotionName?: string },
	overdue = false
): string {
	const when = `${overdue ? 'was due' : 'due'} ${formatDate(d.dueOn)}`;
	if (d.payoff) return d.promotionName ? `${d.promotionName} payoff ${when}` : `Payoff ${when}`;
	return when.charAt(0).toUpperCase() + when.slice(1);
}

/**
 * A promotion inside a card as rows over its payoff plan: when it was
 * bought and for how much, the payment each due date, and the rate after
 * it ends.
 */
export function promotionRows(p: Promotion): PlanRow[] {
	const bought = formatDate(p.purchaseOn);
	return [
		{
			label: 'Bought',
			value: p.purchaseCents != null ? `${bought} for ${formatCents(p.purchaseCents)}` : bought
		},
		{ label: 'Payment', value: `${formatCents(p.paymentCents)} each due date` },
		{ label: 'Rate after', value: formatBp(p.postPromoRateBp) }
	];
}

export type PromotionEdit = { purchase: string; payoffDays: string; lender: string };

/** The payoff settings form, filled from the saved promotion. */
export function promotionEditOf(p: Promotion): PromotionEdit {
	return {
		purchase: p.purchaseCents != null ? centsToInput(p.purchaseCents) : '',
		payoffDays: p.payoffDays != null ? String(p.payoffDays) : '',
		lender: p.lenderBackInterestCents != null ? centsToInput(p.lenderBackInterestCents) : ''
	};
}

/**
 * The payoff settings form as the API takes it. The purchase amount is
 * needed; blank payoff days pay it off by the end date, and a blank
 * lender's figure lets myFi estimate the back-interest.
 */
export function promotionUpdateInput(
	f: PromotionEdit
): { update: PromotionUpdate } | { errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	const update: PromotionUpdate = {};
	const purchase = parseDollars(f.purchase);
	if ('error' in purchase) errors.purchase = purchase.error;
	else update.purchaseCents = purchase.cents;
	if (f.payoffDays.trim() === '') update.clearPayoffDays = true;
	else {
		const r = parsePayoffDays(f.payoffDays);
		if ('error' in r) errors.payoffDays = r.error;
		else update.payoffDays = r.days;
	}
	if (f.lender.trim() === '') update.clearLenderBackInterest = true;
	else {
		const r = parseDollars(f.lender);
		if ('error' in r) errors.lender = r.error;
		else update.lenderBackInterestCents = r.cents;
	}
	if (Object.keys(errors).length > 0) return { errors };
	return { update };
}

/** The promotion form for a charge: what the charge does not already hold. */
export type ChargePromotionForm = {
	name: string;
	endOn: string;
	payment: string;
	postRate: string;
	owed: string;
	payoffDays: string;
	lender: string;
};

type Charge = { id: number; description: string; amountCents: number };

/** The form for making a promotion from a charge: named after it, owing all of it. */
export function chargePromotionForm(t: Charge): ChargePromotionForm {
	return {
		name: t.description,
		endOn: '',
		payment: '',
		postRate: '',
		owed: centsToInput(-t.amountCents),
		payoffDays: '',
		lender: ''
	};
}

/**
 * The form as the API takes it: the charge gives the purchase date and
 * amount. Blank payoff days pay it off by the end date; a blank lender's
 * figure lets myFi estimate the back-interest.
 */
export function promotionFromCharge(
	t: Charge,
	f: ChargePromotionForm
): { body: PromotionInput } | { errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	const name = f.name.trim();
	if (!name) errors.name = 'Enter a name.';
	if (!f.endOn) errors.endOn = 'Enter the end date.';
	const payment = parseDollars(f.payment);
	if ('error' in payment) errors.payment = payment.error;
	const rate = parsePercent(f.postRate);
	if ('error' in rate) errors.postRate = rate.error;
	const owed = parseDollars(f.owed);
	if ('error' in owed) errors.owed = owed.error;
	const days = f.payoffDays.trim() ? parsePayoffDays(f.payoffDays) : null;
	if (days && 'error' in days) errors.payoffDays = days.error;
	const lender = f.lender.trim() ? parseDollars(f.lender) : null;
	if (lender && 'error' in lender) errors.lender = lender.error;
	if ('error' in payment || 'error' in rate || 'error' in owed || Object.keys(errors).length > 0)
		return { errors };
	return {
		body: {
			transactionId: t.id,
			name,
			endOn: f.endOn,
			paymentCents: payment.cents,
			postPromoRateBp: rate.bp,
			balanceCents: owed.cents,
			...(days && 'days' in days ? { payoffDays: days.days } : {}),
			...(lender && 'cents' in lender ? { lenderBackInterestCents: lender.cents } : {})
		}
	};
}

/**
 * The prompt for a past amount due that waits on the person: an overdue
 * payment or payoff, or a payoff whose date passed with a card payment
 * covering it.
 */
export function duePromptText(d: { dueOn: string; overdue: boolean; payoff: boolean }): string {
	const what = `The ${formatDate(d.dueOn)} ${d.payoff ? 'payoff' : 'payment'}`;
	return d.overdue ? `${what} is overdue` : `${what} date has passed`;
}

/**
 * Whether an amount due offers Paid another way: when it is overdue, and for a
 * promotion inside a card also a past payoff that a card payment covered.
 * Only Paid another way pays a card promotion off, since card payments go to
 * the oldest item first and may have been meant for the card.
 */
export function canMarkHandled(
	d: { dueOn: string; overdue: boolean; handled: boolean; payoff: boolean; promotionId?: number },
	today: string
): boolean {
	return d.overdue || (d.payoff && d.promotionId != null && !d.handled && d.dueOn < today);
}
