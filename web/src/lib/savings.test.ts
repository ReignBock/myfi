import { describe, expect, it } from 'vitest';
import {
	checkReasonText,
	coverageRows,
	coverageTotals,
	formatApy,
	interestBars,
	pickText,
	rateDateTaken,
	rateFormFromQuery,
	rateInput,
	rateLine,
	rateWarningDate,
	rateWarningHref,
	rateWarningShowsUpdate,
	rateWarningText,
	shortfallText
} from './savings';

describe('formatApy', () => {
	it('shows two decimals', () => {
		expect(formatApy(410)).toBe('4.10%');
		expect(formatApy(385)).toBe('3.85%');
		expect(formatApy(0)).toBe('0.00%');
		expect(formatApy(10000)).toBe('100.00%');
		expect(formatApy(5)).toBe('0.05%');
	});
	it('gives the rate as a person types it', () => {
		expect(rateInput(410)).toBe('4.10');
		expect(rateInput(0)).toBe('0.00');
	});
});

describe('rateLine', () => {
	it('names the current rate and its date', () => {
		expect(rateLine({ fromOn: '2026-09-01', rateBp: 410 })).toBe('Earning 4.10% since Sep 1, 2026');
	});
	it('says when no rate is set', () => {
		expect(rateLine(undefined)).toBe('No rate set');
	});
});

describe('the rate warning', () => {
	const warning = {
		accountId: 7,
		interestOn: '2026-11-30',
		impliedBp: 385,
		typedBp: 410,
		rateFrom: '2026-11-01'
	};
	it('reads as the design says', () => {
		expect(rateWarningText(warning)).toBe(
			"The rate may have changed. November's interest suggests about 3.85%, not 4.10%."
		);
	});
	it('opens Change rate filled with the implied rate and the period start', () => {
		expect(rateWarningHref(warning)).toBe('/accounts/7?rate=385&from=2026-11-01');
	});
	it('offers Update the rate only with edit rights', () => {
		expect(rateWarningShowsUpdate({ canEdit: true })).toBe(true);
		expect(rateWarningShowsUpdate({ canEdit: false })).toBe(false);
		expect(rateWarningShowsUpdate({})).toBe(false);
	});
	it('dates the warning by the interest payment, with no time', () => {
		expect(rateWarningDate(warning)).toBe('Interest paid Nov 30, 2026');
		expect(rateWarningDate({})).toBe('');
	});
	it('opens Change rate with only the date; the estimate is a hint', () => {
		const q = new URLSearchParams('rate=385&from=2026-11-01');
		expect(rateFormFromQuery(q)).toEqual({
			rate: '',
			from: '2026-11-01',
			hint: "myFi's estimate: about 3.85%"
		});
	});
	it('opens Change rate without a hint when the rate does not read', () => {
		for (const s of [
			'from=2026-11-01',
			'rate=abc&from=2026-11-01',
			'rate=10001&from=2026-11-01',
			'rate=-5&from=2026-11-01',
			'rate=3.85&from=2026-11-01'
		]) {
			expect(rateFormFromQuery(new URLSearchParams(s)), s).toEqual({
				rate: '',
				from: '2026-11-01',
				hint: ''
			});
		}
	});
	it('ignores an address without a good date', () => {
		for (const s of ['', 'rate=385', 'rate=385&from=2026-13-01', 'rate=385&from=yesterday']) {
			expect(rateFormFromQuery(new URLSearchParams(s)), s).toBeNull();
		}
	});
});

describe('rateDateTaken', () => {
	const rates = [
		{ fromOn: '2026-12-01', rateBp: 385 },
		{ fromOn: '2026-09-01', rateBp: 410 }
	];
	it('refuses moving a row onto a date another row has', () => {
		expect(rateDateTaken(rates, '2026-12-01', '2026-09-01')).toBe(
			'There is already a rate from Sep 1, 2026. Correct that one instead.'
		);
	});
	it('lets a row keep its date or move to a free one', () => {
		expect(rateDateTaken(rates, '2026-12-01', '2026-12-01')).toBeNull();
		expect(rateDateTaken(rates, '2026-12-01', '2026-11-15')).toBeNull();
	});
	it('lets Change rate replace a row on the same date', () => {
		expect(rateDateTaken(rates, null, '2026-09-01')).toBeNull();
	});
});

describe('checkReasonText', () => {
	const check = {
		ran: false,
		estimated: false,
		days: 0,
		missingDays: 0,
		interestCents: 0,
		balanceDaysCents: 0,
		impliedBp: 0,
		typedBp: 0,
		differs: false,
		changedInPeriod: false
	};
	it('says why the check did not run, one sentence per reason', () => {
		expect(checkReasonText({ ...check, reason: 'period' })).toBe(
			'The interest payment before this one is more than 45 days or fewer than 20 days earlier, so the rate was not checked.'
		);
		const reasons = [
			'manual',
			'no-interest',
			'no-earlier-payment',
			'period',
			'no-rate',
			'missing-balances',
			'no-balance'
		] as const;
		const texts = reasons.map((reason) => checkReasonText({ ...check, reason }));
		expect(new Set(texts).size).toBe(reasons.length);
		for (const t of texts) expect(t).toMatch(/^[A-Z].*\.$/);
	});
	it('says the interest matches the rate', () => {
		expect(
			checkReasonText({ ...check, ran: true, estimated: true, impliedBp: 408, typedBp: 410 })
		).toBe('The interest paid matches the rate (estimate: about 4.08%).');
	});
	it('says when the interest suggests another rate', () => {
		expect(
			checkReasonText({
				...check,
				ran: true,
				estimated: true,
				impliedBp: 385,
				typedBp: 410,
				differs: true
			})
		).toBe('The interest paid suggests about 3.85%, not 4.10% (estimate).');
	});
	it('says a rate change inside the period stops the warning', () => {
		expect(
			checkReasonText({
				...check,
				ran: true,
				estimated: true,
				impliedBp: 385,
				typedBp: 400,
				differs: true,
				changedInPeriod: true
			})
		).toBe(
			'The rate changed between the last two interest payments, so the interest is not compared with it.'
		);
	});
});

describe('interestBars', () => {
	const month = (n: number, amountCents: number, more = {}) => ({
		month: n,
		amountCents,
		pending: false,
		future: false,
		...more
	});
	it('scales each month to the largest', () => {
		const bars = interestBars([
			month(1, 3105),
			month(2, 6210),
			month(3, 0),
			month(4, 0, { pending: true }),
			month(5, 0, { future: true })
		]);
		expect(bars.map((b) => b.heightPct)).toEqual([50, 100, 0, 0, 0]);
		expect(bars[1]).toEqual({
			label: 'Feb',
			heightPct: 100,
			amountText: '$62.10',
			pending: false,
			future: false
		});
		expect(bars[3]!.pending).toBe(true);
		expect(bars[4]!.future).toBe(true);
	});
	it('draws nothing for a year without interest', () => {
		expect(interestBars([month(1, 0), month(2, 0)]).map((b) => b.heightPct)).toEqual([0, 0]);
	});
});

describe('pickText', () => {
	it('names the latest payment like the pick', () => {
		expect(
			pickText({
				description: 'INTEREST PAID',
				transactionId: 5,
				latest: {
					transactionId: 9,
					on: '2026-11-30',
					amountCents: 6210,
					description: 'INTEREST PAID'
				}
			})
		).toBe(
			'myFi counts transactions like this one as interest: "INTEREST PAID" on Nov 30, 2026, $62.10.'
		);
	});
	it('names the pick alone before a payment comes', () => {
		expect(pickText({ description: 'INTEREST PAID 11/30' })).toBe(
			'myFi counts transactions like this one as interest: "INTEREST PAID 11/30".'
		);
	});
});

describe('shortfallText', () => {
	const one = {
		message: 'Furnace promo',
		amountCents: 119988,
		payoffOn: '2028-01-20',
		totalShortCents: 119988,
		shortCount: 1
	};
	it('names the first short payoff, as the design says', () => {
		expect(shortfallText(one)).toEqual({
			first: 'Savings are $1,199.88 short of the Furnace promo payoff on Jan 20, 2028.'
		});
	});
	it('adds the total short when more than one is short', () => {
		expect(shortfallText({ ...one, totalShortCents: 169988, shortCount: 2 })).toEqual({
			first: 'Savings are $1,199.88 short of the Furnace promo payoff on Jan 20, 2028.',
			all: 'In all, savings are $1,699.88 short.'
		});
	});
});

const payoff = {
	key: 'p1',
	accountId: 3,
	accountName: 'Store card',
	promotionId: 1,
	name: 'Couch promo',
	on: '2027-03-12',
	amountCents: 384000,
	amountUnknown: false,
	predicted: false,
	resultPredicted: false,
	covered: true,
	leftCents: 1461012,
	shortCents: 0
};

const coverage = {
	ran: true,
	savingsCents: 1845012,
	savingsPredicted: false,
	payoffs: [
		payoff,
		{
			...payoff,
			key: 'p2',
			promotionId: 2,
			name: 'Appliance promo',
			on: '2027-08-03',
			amountCents: 920000,
			leftCents: 541012
		},
		{
			...payoff,
			key: 'p3',
			accountId: 4,
			accountName: 'Home loan card',
			promotionId: 3,
			name: 'Furnace promo',
			on: '2028-01-20',
			amountCents: 661000,
			predicted: true,
			resultPredicted: true,
			covered: false,
			leftCents: 0,
			shortCents: 119988
		}
	],
	totalCents: 1965000,
	totalShortCents: 119988,
	shortCount: 1,
	totalShortPredicted: true
};

describe('coverageRows', () => {
	it('lists each payoff with what is left or what is short', () => {
		expect(coverageRows(coverage)).toEqual([
			{
				title: 'Couch promo (Store card)',
				amountText: '$3,840.00',
				byText: 'by Mar 12, 2027',
				result: 'Covered, $14,610.12 left',
				tone: 'ok',
				predicted: false
			},
			{
				title: 'Appliance promo (Store card)',
				amountText: '$9,200.00',
				byText: 'by Aug 3, 2027',
				result: 'Covered, $5,410.12 left',
				tone: 'ok',
				predicted: false
			},
			{
				title: 'Furnace promo (Home loan card)',
				amountText: '$6,610.00',
				byText: 'by Jan 20, 2028',
				result: 'Short by $1,199.88',
				tone: 'short',
				predicted: true
			}
		]);
	});
	it('names a promotion account once', () => {
		const own = {
			...payoff,
			key: 'a5',
			accountId: 5,
			accountName: 'Desk',
			promotionId: undefined,
			name: 'Desk'
		};
		expect(coverageRows({ ...coverage, payoffs: [own] })[0]?.title).toBe('Desk');
	});
	it('says when an amount is not known, and counts nothing for it', () => {
		const unknown = {
			...payoff,
			amountCents: 0,
			amountUnknown: true,
			predicted: true,
			resultPredicted: true,
			covered: false,
			leftCents: 0
		};
		expect(coverageRows({ ...coverage, payoffs: [unknown] })).toEqual([
			{
				title: 'Couch promo (Store card)',
				amountText: 'Amount not known',
				byText: 'by Mar 12, 2027',
				result: 'Not counted',
				tone: 'unknown',
				predicted: true
			}
		]);
	});
});

describe('coverageTotals', () => {
	it('gives all payoffs next to the savings, predicted when an amount is', () => {
		expect(coverageTotals(coverage)).toEqual({
			payoffs: 'All payoffs $19,650.00',
			payoffsPredicted: true,
			savings: 'Savings $18,450.12'
		});
		const confirmed = coverage.payoffs.map((p) => ({ ...p, predicted: false }));
		expect(coverageTotals({ ...coverage, payoffs: confirmed }).payoffsPredicted).toBe(false);
	});
	it('says how many amounts are not known', () => {
		const unknown = { ...payoff, key: 'a9', amountCents: 0, amountUnknown: true };
		expect(coverageTotals({ ...coverage, payoffs: [...coverage.payoffs, unknown] }).payoffs).toBe(
			'All payoffs $19,650.00, not counting 1 amount not known'
		);
		expect(
			coverageTotals({
				...coverage,
				payoffs: [...coverage.payoffs, unknown, { ...unknown, key: 'a8' }]
			}).payoffs
		).toBe('All payoffs $19,650.00, not counting 2 amounts not known');
	});
});
