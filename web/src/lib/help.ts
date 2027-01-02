// What a figure, a heading or a button means, for the "?" beside it
// (HelpTip). Each says what the number counts or what the button does.
// Amounts from the data are marked value.

import type { HelpPart } from './account.ts';
import { formatCents } from './money.ts';

/** Overview's Allocated on finance day, or Due by date without finance days. */
export function allocatedHelp(financeDaysSet: boolean): HelpPart[] {
	return [
		{
			text: financeDaysSet
				? 'What is still to pay on cards, loans and 0% promotions for this finance day, anything overdue, and your Savings deposits still to make. Split bills and the Spending Budget are on the Finance day screen, not in this amount.'
				: 'What is still to pay on the next due date of each card, loan and 0% promotion, plus anything overdue.'
		}
	];
}

/** Overview's Balance after allocation, with the two amounts it comes from. */
export function afterAllocationHelp(cashCents: number, leftAfterCents: number): HelpPart[] {
	return [
		{ text: 'What is left of checking and savings after what is allocated: ' },
		{ text: formatCents(cashCents), value: true },
		{ text: ' less ' },
		{ text: formatCents(cashCents - leftAfterCents), value: true },
		{
			text: '. A Savings deposit comes off until it arrives in savings, so the figure rises again then.'
		}
	];
}

export const criticalDebtHelp: HelpPart[] = [
	{ text: 'What you owe on credit cards, plus 0% promotions that end within 3 months.' }
];

export const longTermDebtHelp: HelpPart[] = [
	{ text: 'What you owe on loans, plus 0% promotions that end more than 3 months from now.' }
];

/** A checking account's Available. */
export const availableHelp: HelpPart[] = [
	{
		text: 'What the bank says you can use right now. It can be lower than the balance while a transaction is pending or a deposit is on hold.'
	}
];

/** What the Income page is for. */
export const incomeHelp: HelpPart[] = [
	{
		text: 'Income that repeats, such as a salary. It is for planning: myFi counts it on your finance days and in the look-ahead.'
	}
];

export const nextPayHelp: HelpPart[] = [
	{ text: 'The next pay date with no deposit linked to it yet, and all the pay due that day.' }
];

export const incomeMonthHelp: HelpPart[] = [
	{ text: 'All the pay your schedules bring this calendar month, arrived or not.' }
];

/** The pay form's On a weekend or holiday. */
export const closedDayHelp: HelpPart[] = [
	{
		text: 'What happens to pay due on a Saturday, a Sunday, or a day US banks are closed: the 11 Federal Reserve holidays.'
	}
];

/** Sync now; left is how many runs remain, when known. */
export function syncNowHelp(left?: number): HelpPart[] {
	const parts: HelpPart[] = [
		{
			text: 'Reads the latest balances and transactions from SimpleFIN Bridge. myFi also does this once a day on its own. You can sync every 15 minutes, up to 10 times in 24 hours.'
		}
	];
	if (left !== undefined) parts.push({ text: ' Left now: ' }, { text: `${left}`, value: true });
	return parts;
}

/** The + button on an account. */
export function addHelp(manual: boolean): HelpPart[] {
	return [
		{
			text: manual
				? 'Adds a transaction to this account. With a date after today, or a repeat, it is added as expected.'
				: 'Adds a bill paid from this account, or a deposit you expect. The bank sends what has already happened.'
		}
	];
}

/** A finance day's first figure. */
export const afterFinanceDayHelp: HelpPart[] = [
	{
		text: 'What is left of checking and savings after everything in Pay before the next finance day, your Savings deposits, what is left of your Spending Budget, card charges made this period, and money out you added for a day before the next finance day. Pay due by today counts, later pay does not. A Savings deposit comes off until it arrives in savings, so the figure rises again then.'
	}
];

/** The Savings deposits on a finance day. */
export const depositStepsHelp: HelpPart[] = [
	{
		text: 'What you plan to move into savings on each finance day. Done counts a deposit as moved before the bank shows it.'
	}
];

/** The promotions a savings account pays off. */
export const paysOffHelp: HelpPart[] = [
	{
		text: 'The 0% promotions paid off from this account. The earliest takes its amount first, so a later one can be short.'
	}
];

/** The account of a 0% promotion's payoff. */
export const payoffAccountHelp: HelpPart[] = [
	{ text: 'The savings account whose money pays this promotion off.' }
];

/** The look-ahead's lowest balance. */
export function lowestPointHelp(cents: number): HelpPart[] {
	const text =
		'The lowest that checking and savings are expected to go in the next 12 months. Under it are the day and the largest amount that comes off that day.';
	return [
		{ text: cents < 0 ? `${text} Below zero, there is not enough to cover that day.` : text }
	];
}

export const lookAheadHelp: HelpPart[] = [
	{
		text: 'Where checking and savings are heading over the next 12 months. Pay is added on its date. Amounts due, bills, expected transactions and the Spending Budget come off on theirs. A Savings deposit moves from its account to savings on each finance day. The dot marks the lowest day.'
	}
];

export const balancesHelp: HelpPart[] = [
	{
		text: 'Lists the balance expected on each finance day in the chart. Open a day to see what changed it since the one before.'
	}
];

/** The oldest unpaid due date of a bill. listed says that the page has Payments. */
export function billDueHelp(listed: boolean): HelpPart[] {
	const text = 'The oldest due date that is not paid yet.';
	return [{ text: listed ? `${text} Later ones are under Payments.` : text }];
}

/**
 * What a bill expects: its own amount, or what its account asks for. bill and due
 * say whether the person can change the bill and that due date.
 */
export function billExpectedHelp(ofAccount: boolean, bill: boolean, due: boolean): HelpPart[] {
	if (ofAccount) return [{ text: "What is due that day, from the account's details and balance." }];
	const ways = [
		bill && 'Edit in the menu changes it from now on.',
		due && 'Edit under Payments changes it for one date.'
	].filter(Boolean);
	return [{ text: ['What that due date should cost.', ...ways].join(' ') }];
}

export const billLastPaidHelp: HelpPart[] = [
	{
		text: 'What the newest paid due date cost: its linked transactions, or the amount someone typed.'
	}
];

/** The account of a bill. */
export const paidFromHelp: HelpPart[] = [
	{
		text: 'The account this bill comes out of. Finance day counts the bill in the panel that holds the account. Each panel has its own default paying account.'
	}
];
