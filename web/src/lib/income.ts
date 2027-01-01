// The Income screen: schedules in words, the pay form, and the key figures.
// Display only: the server works out every pay date. Money is integer cents.

import type { FigureData } from './accountFigures.ts';
import type { components } from './api/schema';
import { formatDate } from './dates.svelte.ts';
import { ordinal } from './financeday.ts';
import { incomeMonthHelp, nextPayHelp } from './help.ts';
import { figureMoney, parseDollars } from './money.ts';

type ClosedDay = components['schemas']['ClosedDay'];
type Income = components['schemas']['Income'];
type PaySchedule = components['schemas']['PaySchedule'];
type PaySourceInput = components['schemas']['PaySourceInput'];

type Schedule = { schedule: PaySchedule; day1?: number; day2?: number };

/** The days a schedule pays on: "On the 5th and 20th". */
export function scheduleDays(p: Schedule): string {
	switch (p.schedule) {
		case 'weekly':
			return 'Every week';
		case 'biweekly':
			return 'Every two weeks';
		case 'semimonthly':
			return `On the ${ordinal(p.day1 ?? 1)} and ${ordinal(p.day2 ?? 15)}`;
		case 'monthly':
			return `On the ${ordinal(p.day1 ?? 1)}`;
	}
}

/** A pay source's schedule in words, with its first date and its end. */
export function scheduleText(p: Schedule & { startOn: string; stoppedOn?: string }): string {
	const text = `${scheduleDays(p)} from ${formatDate(p.startOn)}`;
	return p.stoppedOn ? `${text}, until ${formatDate(p.stoppedOn)}` : text;
}

export const scheduleLabels: Record<PaySchedule, string> = {
	weekly: 'Every week',
	biweekly: 'Every two weeks',
	semimonthly: 'Twice a month',
	monthly: 'Once a month'
};

/** What pay does when its date is a weekend or a bank holiday. */
export const closedDayLabels: Record<ClosedDay, string> = {
	before: 'Pay the business day before',
	after: 'Pay the business day after',
	keep: 'Keep the date'
};

export type PaySourceForm = {
	accountId: number | null;
	name: string;
	amount: string;
	schedule: PaySchedule;
	day1: string;
	day2: string;
	startOn: string;
	stoppedOn: string;
	closedDay: ClosedDay;
};

function dayOf(s: string): number | null {
	const t = s.trim();
	if (!/^\d{1,2}$/.test(t)) return null;
	const n = parseInt(t, 10);
	return n >= 1 && n <= 31 ? n : null;
}

/** The request for a pay source, or a message for each field that is wrong. */
export function paySourceInput(
	f: PaySourceForm
): { accountId: number; input: PaySourceInput } | { errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	if (f.accountId == null) errors.accountId = 'Choose the account the pay arrives in.';
	const name = f.name.trim();
	if (name === '') errors.name = 'Enter a name.';
	const amount = parseDollars(f.amount);
	if ('error' in amount) errors.amount = amount.error;
	let day1: number | null = null;
	let day2: number | null = null;
	if (f.schedule === 'monthly' || f.schedule === 'semimonthly') {
		day1 = dayOf(f.day1);
		if (day1 == null) errors.day1 = 'Choose a day from 1 to 31.';
	}
	if (f.schedule === 'semimonthly') {
		day2 = dayOf(f.day2);
		if (day2 == null) errors.day2 = 'Choose a day from 1 to 31.';
		else if (day2 === day1) errors.day2 = 'Choose a different second day.';
	}
	if (f.startOn === '') errors.startOn = 'Enter the first pay date.';
	else if (f.stoppedOn !== '' && f.stoppedOn <= f.startOn)
		errors.stoppedOn = 'The last day must be after the first pay date.';
	if (Object.keys(errors).length > 0 || 'error' in amount || f.accountId == null) {
		return { errors };
	}
	return {
		accountId: f.accountId,
		input: {
			name,
			amountCents: amount.cents,
			schedule: f.schedule,
			...(day1 != null ? { day1 } : {}),
			...(day2 != null ? { day2 } : {}),
			startOn: f.startOn,
			...(f.stoppedOn !== '' ? { stoppedOn: f.stoppedOn } : {}),
			closedDay: f.closedDay
		}
	};
}

/**
 * The form a 422 field goes on. A field the form does not show goes to
 * `top`, the message above the buttons.
 */
export function payFormField(serverField: string | undefined): string {
	switch (serverField) {
		case 'amountCents':
			return 'amount';
		case 'name':
		case 'day1':
		case 'day2':
		case 'startOn':
		case 'stoppedOn':
		case 'closedDay':
			return serverField;
		default:
			return 'top';
	}
}

/** The query for a schedule's next dates, or null while the form lacks a value it needs. */
export function previewQuery(f: PaySourceForm) {
	const r = paySourceInput({ ...f, accountId: 0, name: 'Pay', amount: '1' });
	if ('errors' in r) return null;
	const { schedule, startOn, day1, day2, stoppedOn, closedDay } = r.input;
	return { schedule, startOn, day1, day2, stoppedOn, closedDay };
}

/**
 * The key figures: the next pay date with everything that arrives on it, and
 * what the schedules pay this calendar month.
 */
export function incomeFigures(income: Income): FigureData[] {
	const out: FigureData[] = [];
	const dated = income.sources.filter((s) => s.next);
	const on = dated.map((s) => s.next!.on).sort()[0];
	if (on) {
		const first = dated.filter((s) => s.next!.on === on);
		out.push({
			label: 'Next pay',
			value: figureMoney(first.reduce((sum, s) => sum + s.paySource.amountCents, 0)),
			note: `${formatDate(on)}: ${first.map((s) => s.paySource.name).join(', ')}`,
			help: nextPayHelp
		});
	}
	out.push({
		label: 'This month',
		value: figureMoney(income.monthCents),
		note: `${income.monthCount} ${income.monthCount === 1 ? 'payment' : 'payments'}`,
		help: incomeMonthHelp
	});
	return out;
}
