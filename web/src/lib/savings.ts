// The savings account screen: how the rate, the rate check, the interest
// earned, the interest pick and the coverage of the 0% payoffs read, and the
// rate and shortfall warnings on the Overview.
// Rates are basis points (an APY) and amounts integer cents; only bar
// heights are fractions.

import type { components } from './api/schema';
import { exactDollars } from './expectedMatch.ts';
import { monthShort, monthName } from './months.ts';
import { formatDate } from './dates.svelte.ts';

type SavingsRate = components['schemas']['SavingsRate'];
type RateCheck = components['schemas']['RateCheck'];
type InterestMonth = components['schemas']['InterestMonth'];
type InterestPick = components['schemas']['InterestPick'];
type Attention = components['schemas']['Attention'];

/** A rate with two decimals: 410 becomes "4.10%". */
export function formatApy(bp: number): string {
	return `${rateInput(bp)}%`;
}

/** A rate as a person types it: 410 becomes "4.10". */
export function rateInput(bp: number): string {
	return `${Math.floor(bp / 100)}.${String(bp % 100).padStart(2, '0')}`;
}

/** "Earning 4.10% since Sep 1, 2026", or "No rate set". */
export function rateLine(current?: SavingsRate): string {
	if (!current) return 'No rate set';
	return `Earning ${formatApy(current.rateBp)} since ${formatDate(current.fromOn)}`;
}

type Warning = Pick<Attention, 'interestOn' | 'impliedBp' | 'typedBp'>;

/** "The rate may have changed. November's interest suggests about 3.85%, not 4.10%." */
export function rateWarningText(a: Warning): string {
	const month = monthName((a.interestOn ?? '').slice(0, 7));
	return `The rate may have changed. ${month}'s interest suggests about ${formatApy(a.impliedBp ?? 0)}, not ${formatApy(a.typedBp ?? 0)}.`;
}

/** The rate warning's date: the interest payment's day, with no time. */
export function rateWarningDate(a: Pick<Attention, 'interestOn'>): string {
	return a.interestOn ? `Interest paid ${formatDate(a.interestOn)}` : '';
}

/** The query Update the rate adds to the account: "?rate=385&from=2026-11-01". */
export function rateWarningQuery(a: Pick<Attention, 'impliedBp' | 'rateFrom'>): string {
	return `?rate=${a.impliedBp ?? 0}&from=${a.rateFrom ?? ''}`;
}

/** Whether a rate warning offers Update the rate: only with edit rights on the account. */
export function rateWarningShowsUpdate(a: Pick<Attention, 'canEdit'>): boolean {
	return a.canEdit === true;
}

/** Where Update the rate leads: the account, with Change rate open on the period start. */
export function rateWarningHref(
	a: Pick<Attention, 'accountId' | 'impliedBp' | 'rateFrom'>
): string {
	return `/accounts/${a.accountId}${rateWarningQuery(a)}`;
}

const dayPattern = /^(\d{4})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$/;

/**
 * The Change rate form from ?rate=&from=, as Update the rate opens it: the
 * day only, with the rate field empty. myFi's estimate (?rate=, basis points
 * 0 to 10000) shows beside the field as a hint, not as the value, so a
 * guess is never saved as the bank's APY. Null without a good day.
 */
export function rateFormFromQuery(
	params: URLSearchParams
): { rate: string; from: string; hint: string } | null {
	const rate = params.get('rate') ?? '';
	const from = params.get('from') ?? '';
	if (!dayPattern.test(from)) return null;
	const bp = /^\d{1,5}$/.test(rate) ? parseInt(rate, 10) : -1;
	const hint = bp >= 0 && bp <= 10000 ? `myFi's estimate: about ${formatApy(bp)}` : '';
	return { rate: '', from, hint };
}

/**
 * Why correcting the row from was onto the day on is refused: another row
 * already has that day, and saving would overwrite it. Null when the save
 * may go ahead. Change rate (was null) replaces a row on its day.
 */
export function rateDateTaken(
	rates: Pick<SavingsRate, 'fromOn'>[],
	was: string | null,
	on: string
): string | null {
	if (was === null || was === on || !rates.some((r) => r.fromOn === on)) return null;
	return `There is already a rate from ${formatDate(on)}. Correct that one instead.`;
}

const notChecked = ', so the rate was not checked.';

const reasons: Record<NonNullable<RateCheck['reason']>, string> = {
	manual: 'The rate is checked only on a synced account.',
	'no-interest': `No interest payment yet${notChecked}`,
	'no-earlier-payment': `There is no earlier interest payment to measure from${notChecked}`,
	period: `The interest payment before this one is more than 45 days or fewer than 20 days earlier${notChecked}`,
	'no-rate': `Some days since the interest payment before this one have no rate${notChecked}`,
	'missing-balances': `More than 3 days since the interest payment before this one have no balance${notChecked}`,
	'no-balance': `The balances since the interest payment before this one give no rate${notChecked}`
};

/** What the check of the newest interest payment found, or why it did not run. */
export function checkReasonText(c: RateCheck): string {
	if (!c.ran) return reasons[c.reason ?? 'no-interest'];
	if (c.changedInPeriod) {
		return 'The rate changed between the last two interest payments, so the interest is not compared with it.';
	}
	if (c.differs) {
		return `The interest paid suggests about ${formatApy(c.impliedBp)}, not ${formatApy(c.typedBp)} (estimate).`;
	}
	return `The interest paid matches the rate (estimate: about ${formatApy(c.impliedBp)}).`;
}

export type Bar = {
	/** The month's short name: "Nov". */
	label: string;
	/** The bar's height in percent of the largest month. */
	heightPct: number;
	/** "$62.10". */
	amountText: string;
	pending: boolean;
	future: boolean;
};

/**
 * One bar per month, scaled so the largest month is 100. A month without
 * interest, pending or still to come, has a height of 0.
 */
export function interestBars(months: InterestMonth[]): Bar[] {
	const max = months.reduce((m, x) => Math.max(m, x.amountCents), 0);
	return months.map((m) => ({
		label: monthShort(`2000-${String(m.month).padStart(2, '0')}`),
		heightPct: max > 0 ? (m.amountCents / max) * 100 : 0,
		amountText: exactDollars(m.amountCents),
		pending: m.pending,
		future: m.future
	}));
}

/**
 * The pick as the screen says it: "myFi counts transactions like this one as
 * interest: "INTEREST PAID" on Nov 30, $62.10." The latest matching payment
 * gives the date and amount; before one comes, the pick's description alone.
 */
export function pickText(p: InterestPick): string {
	const start = 'myFi counts transactions like this one as interest:';
	if (!p.latest) return `${start} "${p.description}".`;
	const l = p.latest;
	return `${start} "${l.description}" on ${formatDate(l.on)}, ${exactDollars(l.amountCents)}.`;
}

type SavingsCoverage = components['schemas']['SavingsCoverage'];

type Shortfall = Pick<
	Attention,
	'message' | 'amountCents' | 'payoffOn' | 'totalShortCents' | 'shortCount'
>;

/**
 * The shortfall warning: first, "Savings are $1,199.88 short of the Furnace
 * promo payoff on Jan 20, 2028.", names the first short payoff (its
 * promotion's name is the message). all, "In all, savings are $1,699.88
 * short.", gives the total short when more than one is short. Each takes its
 * own Predicted tag: `predicted` for first, `totalShortPredicted` for all.
 */
export function shortfallText(a: Shortfall): { first: string; all?: string } {
	const first = `Savings are ${exactDollars(a.amountCents ?? 0)} short of the ${a.message} payoff on ${formatDate(a.payoffOn ?? '')}.`;
	if ((a.shortCount ?? 0) < 2) return { first };
	return { first, all: `In all, savings are ${exactDollars(a.totalShortCents ?? 0)} short.` };
}

export type CoverageRow = {
	/** "Couch promo (Store card)", or the name alone for a promotion account. */
	title: string;
	/** "$3,840.00", or "Amount not known". */
	amountText: string;
	/** "by Mar 12, 2027". */
	byText: string;
	/** "Covered, $14,610.12 left", "Short by $1,199.88", or "Not counted". */
	result: string;
	tone: 'ok' | 'short' | 'unknown';
	/** The result depends on a predicted amount or on predicted savings. */
	predicted: boolean;
};

/**
 * The coverage list's rows, in the server's order: each payoff with what the
 * savings hold after it, or what they lack for it. A payoff whose amount is
 * not known takes nothing and is neither.
 */
export function coverageRows(c: SavingsCoverage): CoverageRow[] {
	return c.payoffs.map((p) => {
		const row: CoverageRow = {
			title: p.name === p.accountName ? p.name : `${p.name} (${p.accountName})`,
			amountText: p.amountUnknown ? 'Amount not known' : exactDollars(p.amountCents),
			byText: `by ${formatDate(p.on)}`,
			result: 'Not counted',
			tone: 'unknown',
			predicted: p.resultPredicted
		};
		if (p.amountUnknown) return row;
		if (p.covered)
			return { ...row, result: `Covered, ${exactDollars(p.leftCents)} left`, tone: 'ok' };
		return { ...row, result: `Short by ${exactDollars(p.shortCents)}`, tone: 'short' };
	});
}

/**
 * The line under the list: "All payoffs $19,650.00" next to "Savings
 * $18,450.12". The total adds the known amounts only, so it says how many are
 * not known: "All payoffs $19,650.00, not counting 1 amount not known".
 * payoffsPredicted is true when a predicted amount is part of it.
 */
export function coverageTotals(c: SavingsCoverage): {
	payoffs: string;
	payoffsPredicted: boolean;
	savings: string;
} {
	const unknown = c.payoffs.filter((p) => p.amountUnknown).length;
	const all = `All payoffs ${exactDollars(c.totalCents)}`;
	return {
		payoffs:
			unknown === 0
				? all
				: `${all}, not counting ${unknown} ${unknown === 1 ? 'amount' : 'amounts'} not known`,
		payoffsPredicted: c.payoffs.some((p) => !p.amountUnknown && p.predicted),
		savings: `Savings ${exactDollars(c.savingsCents)}`
	};
}
