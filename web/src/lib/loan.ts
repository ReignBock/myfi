// The loan page's logic: each payment's split as bar segments, the
// whole-loan chart's columns, the what-if inputs, and the comparison text.
// Amounts are integer cents; only bar widths and heights are fractions.
import type { components } from './api/schema.d.ts';
import { exactMoney } from './expectedMatch.ts';
import { parseDollars, parsePercent } from './money.ts';
import { formatDate } from './dates.svelte.ts';
import { monthShort } from './months.ts';
import { formatApy, rateInput } from './savings.ts';

type LoanPayment = components['schemas']['LoanPayment'];
type LoanComparison = components['schemas']['LoanComparison'];
type SavingsChoice = components['schemas']['SavingsChoice'];

type SplitKey = 'principal' | 'interest' | 'escrow';

type Split = Pick<LoanPayment, 'principalCents' | 'interestCents' | 'escrowCents'>;

type Segment = {
	key: SplitKey;
	cents: number;
	/** Where the segment starts and how wide it is, in percent of the bar. */
	x: number;
	width: number;
	/** "Principal $300.25". */
	label: string;
};

const names: Record<SplitKey, string> = {
	principal: 'Principal',
	interest: 'Interest',
	escrow: 'Escrow'
};

function parts(s: Split): [SplitKey, number][] {
	return [
		['principal', s.principalCents],
		['interest', s.interestCents],
		['escrow', s.escrowCents]
	];
}

/**
 * A payment's split as bar segments, principal first. Widths follow the
 * cents and sum to 100. A part of 0 is left out, so a loan without escrow
 * shows no escrow, and a missed payment has no segments.
 */
export function splitSegments(s: Split, currency: string): Segment[] {
	const shown = parts(s).filter(([, c]) => c > 0);
	const total = shown.reduce((sum, [, c]) => sum + c, 0);
	let x = 0;
	return shown.map(([key, cents]) => {
		const width = (cents / total) * 100;
		const seg = { key, cents, x, width, label: `${names[key]} ${exactMoney(cents, currency)}` };
		x += width;
		return seg;
	});
}

/** The split in one line: "Principal $300.25, interest $1,239.04, escrow $600.71". */
export function splitText(s: Split, currency: string): string {
	const shown = parts(s).filter(([, c]) => c > 0);
	if (shown.length === 0) return 'No payment';
	const text = shown
		.map(([key, c]) => `${names[key].toLowerCase()} ${exactMoney(c, currency)}`)
		.join(', ');
	return text.charAt(0).toUpperCase() + text.slice(1);
}

/** 70 becomes "5 years 10 months". */
export function monthsText(n: number): string {
	const years = Math.floor(n / 12);
	const months = n % 12;
	const out: string[] = [];
	if (years > 0) out.push(`${years} ${years === 1 ? 'year' : 'years'}`);
	if (months > 0 || years === 0) out.push(`${months} ${months === 1 ? 'month' : 'months'}`);
	return out.join(' ');
}

/** "2047-03-01" becomes "Mar 2047": the month labels at the ends of the whole-loan chart. */
export function monthYear(d: string): string {
	return `${monthShort(d.slice(0, 7))} ${d.slice(0, 4)}`;
}

/**
 * Each side's savings less what it still owes, on the day paying faster
 * ends the loan, and which side is ahead and by how much.
 */
export function comparisonWinner(
	c: Pick<LoanComparison, 'fastSavingsCents' | 'saveSavingsCents' | 'saveOwedCents'>
): { fast: number; save: number; side: 'fast' | 'save' | null; byCents: number } {
	const fast = c.fastSavingsCents;
	const save = c.saveSavingsCents - c.saveOwedCents;
	const d = fast - save;
	return { fast, save, side: d > 0 ? 'fast' : d < 0 ? 'save' : null, byCents: Math.abs(d) };
}

/** How much sooner paying faster ends the loan: "5 years 10 months", or null. */
export function soonerText(c: Pick<LoanComparison, 'baseMonths' | 'fastMonths'>): string | null {
	const sooner = c.baseMonths - c.fastMonths;
	return sooner > 0 ? monthsText(sooner) : null;
}

/**
 * The extra amount slider's top, in dollars: 10 times the regular payment rounded up to $5, at
 * least $100.
 */
export function sliderMaxDollars(paymentCents: number | undefined): number {
	return Math.max(100, Math.ceil(((paymentCents ?? 0) * 10) / 500) * 5);
}

/** A typed extra amount as the slider's position in dollars, kept between 0 and max. */
export function sliderDollars(extra: string, max: number): number {
	const e = parseDollars(extra);
	if ('error' in e) return 0;
	return Math.min(max, e.cents / 100);
}

/**
 * Which choice the savings account list shows for the rate field: the
 * chosen account while its rate is in the field, else another account with
 * that rate, else "custom".
 */
export function rateChoice(
	rate: string,
	options: ComparisonChoices['options'],
	chosen: number | 'custom' | null
): number | 'custom' {
	const r = parsePercent(rate);
	if ('error' in r) return 'custom';
	const same = options.filter((o) => {
		const p = parsePercent(o.rate);
		return !('error' in p) && p.bp === r.bp;
	});
	if (same.some((o) => o.accountId === chosen)) return chosen as number;
	return same[0]?.accountId ?? 'custom';
}

export type WhatIfQuery = { extraCents?: number; savingsRateBp?: number };

/**
 * The what-if inputs as the loan request's query. A blank extra amount, or 0,
 * asks for the loan as it is, and nothing is sent; the extra alone redraws the
 * schedule; with a rate too the comparison comes back. Each field that does
 * not parse gets a message.
 */
export function whatIfQuery(
	extra: string,
	rate: string
): { query: WhatIfQuery } | { errors: Record<string, string> } {
	if (/^\$?(0+\.?0{0,2}|\.0{1,2})?$/.test(extra.trim())) return { query: {} };
	const errors: Record<string, string> = {};
	const query: WhatIfQuery = {};
	const e = parseDollars(extra);
	if ('error' in e) errors.extra = e.error;
	else query.extraCents = e.cents;
	if (rate.trim()) {
		const r = parsePercent(rate);
		if ('error' in r) errors.rate = r.error;
		else query.savingsRateBp = r.bp;
	}
	return Object.keys(errors).length > 0 ? { errors } : { query };
}

type Column = {
	on: string;
	estimated: boolean;
	future: boolean;
	/** Bottom to top: principal, interest, escrow. y counts down from the top. */
	rects: { key: SplitKey; y: number; height: number }[];
	/** "Sep 1, 2026 (estimate): principal $88.00, interest $12.00, escrow $50.00". */
	text: string;
};

/**
 * The whole-loan chart: one column per payment, scaled so the largest
 * payment fills height. todayIndex is the first future column, or the
 * number of columns when none is in the future.
 */
export function scheduleColumns(
	payments: LoanPayment[],
	currency: string,
	height = 100
): { columns: Column[]; todayIndex: number } {
	const total = (p: LoanPayment) => p.principalCents + p.interestCents + p.escrowCents;
	const max = payments.reduce((m, p) => Math.max(m, total(p)), 0);
	const columns = payments.map((p) => {
		let bottom = height;
		const rects = parts(p)
			.filter(([, c]) => c > 0)
			.map(([key, c]) => {
				const h = (c / max) * height;
				bottom -= h;
				return { key, y: bottom, height: h };
			});
		const text = splitText(p, currency);
		const split = text.charAt(0).toLowerCase() + text.slice(1);
		const mark = p.estimated ? ' (estimate)' : '';
		return {
			on: p.on,
			estimated: p.estimated,
			future: p.future,
			rects,
			text: `${formatDate(p.on)}${mark}: ${split}`
		};
	});
	const first = payments.findIndex((p) => p.future);
	return { columns, todayIndex: first === -1 ? payments.length : first };
}

type ComparisonChoices = {
	/** The savings account the comparison starts on, null without one. */
	accountId: number | null;
	/** Its rate as the rate field holds it: "4.10". */
	rate: string;
	options: { accountId: number; label: string; rate: string }[];
};

/**
 * The savings accounts the comparison offers, in the server's order (largest
 * balance first). It starts on the first, with its rate in the field; a
 * person may pick another or type a rate of their own.
 */
export function comparisonChoices(list: SavingsChoice[]): ComparisonChoices {
	const options = list.map((c) => ({
		accountId: c.accountId,
		label: `${c.name}, ${formatApy(c.rateBp)}`,
		rate: rateInput(c.rateBp)
	}));
	const first = options[0];
	return { accountId: first?.accountId ?? null, rate: first?.rate ?? '', options };
}
