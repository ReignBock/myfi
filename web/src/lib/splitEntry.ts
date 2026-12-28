// A payment in a group's month that its bill does not hold: the split of one
// transaction, or a due date of a split that ended. The forms that change one
// and that split a transaction.

import type { components } from './api/schema';
import {
	billProblem,
	cents,
	dateError,
	maxComment,
	maxName,
	transactionName,
	type SplitFormState
} from './bills.ts';
import { centsToInput, parseDollars } from './money.ts';
import {
	entrySplit,
	entrySplitErrors,
	entrySplitInput,
	portionsInput,
	splitChanged,
	type EntrySplitState
} from './portions.ts';

type Schemas = components['schemas'];
export type SplitEntryDetail = Schemas['SplitEntryDetail'];

/** The query of Splits for a payment. Without a month Splits finds it. */
export function entryQuery(groupId: number, entryId: number, month?: string): string {
	return `group=${groupId}${month ? `&month=${month}` : ''}&entry=${entryId}`;
}

export type EntryFormState = EntrySplitState & {
	name: string;
	date: string;
	amount: string;
	comment: string;
	today: string;
};

export function entryForm(
	d: SplitEntryDetail,
	members: { id: number }[],
	today: string
): EntryFormState {
	return {
		...entrySplit(d.entry, members, d.people),
		name: d.entry.name,
		date: d.entry.date,
		amount: d.entry.actualCents != null ? centsToInput(d.entry.actualCents) : '',
		comment: d.entry.comment,
		today
	};
}

function textErrors(name: string, comment: string): Record<string, string> {
	const errors: Record<string, string> = {};
	if (name.trim() === '') errors.name = 'Enter a name.';
	else if ([...name.trim()].length > maxName) errors.name = `A name is 1 to ${maxName} characters.`;
	if ([...comment.trim()].length > maxComment)
		errors.comment = `A comment is at most ${maxComment} characters.`;
	return errors;
}

/** The form's problems, by field. A value that did not change has none. */
export function validateEntry(f: EntryFormState, was: EntryFormState): Record<string, string> {
	const errors = { ...textErrors(f.name, f.comment), ...entrySplitErrors(f, was) };
	if (f.date !== was.date) {
		const text = dateError(f.date, f.today);
		if (text) errors.date = text;
	}
	if (f.amount !== was.amount && f.amount.trim() !== '') {
		const r = parseDollars(f.amount);
		if ('error' in r) errors.amount = r.error;
	}
	return errors;
}

function amountInput(amount: string, was: string): Schemas['SplitEntryInput'] {
	if (amount.trim() === was) return {};
	return amount.trim() === '' ? { clearActual: true } : { actualCents: cents(amount) };
}

/** Only what the person changed. An amount that is emptied is cleared. */
export function toEntryInput(f: EntryFormState, was: EntryFormState): Schemas['SplitEntryInput'] {
	return {
		...(f.name.trim() !== was.name ? { name: f.name.trim() } : {}),
		...(f.date !== was.date ? { date: f.date } : {}),
		...amountInput(f.amount, was.amount),
		...(f.comment.trim() !== was.comment ? { comment: f.comment.trim() } : {}),
		...entrySplitInput(f, was)
	};
}

/** A 422's message on its form field, or on top when the form has no such field. */
export function entryProblem(problem: {
	field?: string;
	detail?: string;
	title: string;
}): Record<string, string> {
	const at = { actualCents: 'amount', date: 'date' }[problem.field ?? ''];
	return at ? { [at]: problem.detail ?? problem.title } : billProblem(problem);
}

/** The problems of the name and comment of a transaction's new split. */
export const validateTransactionSplit = textErrors;

export function toTransactionSplit(
	name: string,
	comment: string,
	s: SplitFormState
): Schemas['TransactionSplitInput'] {
	return {
		groupId: s.groupId!,
		billTypeId: s.billTypeId!,
		payerId: s.payerId!,
		name: name.trim(),
		...(comment.trim() !== '' ? { comment: comment.trim() } : {}),
		...(s.own ? { portions: portionsInput(s.portions) } : {})
	};
}

/**
 * What a person typed on the split of a transaction, which goes with it: "its
 * comment and its own percentages". Null when that is nothing.
 */
export function splitLoss(
	entry: Pick<Schemas['SplitEntry'], 'name' | 'comment' | 'portions'>,
	description: string,
	type: Schemas['BillType'] | undefined
): string | null {
	const lost = [
		entry.name !== transactionName(description) && 'its name',
		entry.comment !== '' && 'its comment',
		splitChanged(entry.portions, type) && 'its own percentages'
	].filter((x) => x !== false);
	if (lost.length === 0) return null;
	return lost.length === 1 ? lost[0]! : `${lost.slice(0, -1).join(', ')} and ${lost.at(-1)}`;
}
