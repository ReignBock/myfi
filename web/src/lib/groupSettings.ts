// Group settings: the checks and request bodies for the group name and bill
// types. Percentages stay text until they are parsed into basis points.

import type { components } from './api/schema';
import { formatBp } from './money.ts';
import { portionErrors, portionsInput, typePortions, type PortionText } from './portions.ts';

type BillType = components['schemas']['BillType'];
type BillTypeInput = components['schemas']['BillTypeInput'];

/** The longest group and bill type name the server takes. */
export const maxName = 60;
/** How many people a group may have. */
export const maxMembers = 4;

function length(s: string): number {
	return [...s].length;
}

/** The problem with a group or bill type name, or null when it can be sent. */
export function nameError(name: string): string | null {
	const n = name.trim();
	if (n === '') return 'Enter a name.';
	if (length(n) > maxName) return `The name must be at most ${maxName} characters.`;
	return null;
}

/**
 * An even split of 100% over the members, as text. The basis points that do
 * not divide evenly go one each to the first members: 3 people get 33.34,
 * 33.33, and 33.33.
 */
export function evenPortions(members: { id: number }[]): PortionText[] {
	const n = members.length;
	if (n === 0) return [];
	const base = Math.floor(10000 / n);
	const extra = 10000 - base * n;
	return members.map((m, i) => ({
		personId: m.id,
		percent: formatBp(base + (i < extra ? 1 : 0)).slice(0, -1)
	}));
}

export type BillTypeForm = { name: string; portions: PortionText[] };

/** A bill type's percentages as text, one per member; a member it does not name gets 0. */
export function billTypeForm(type: BillType | null, members: { id: number }[]): BillTypeForm {
	if (!type) return { name: '', portions: evenPortions(members) };
	return {
		name: type.name,
		portions: typePortions(type, members)
	};
}

/**
 * The bill type form's problems, by field: name, portions, and
 * portion-<personId> for one percentage. Empty when the form can be sent.
 */
export function validateBillType(f: BillTypeForm): Record<string, string> {
	const name = nameError(f.name);
	return { ...(name ? { name } : {}), ...portionErrors(f.portions) };
}

/** The request body for a bill type form that validateBillType accepts. */
export function toBillTypeInput(f: BillTypeForm): BillTypeInput {
	return { name: f.name.trim(), portions: portionsInput(f.portions) };
}

/**
 * A 422's message placed on its form field. A field the form does not show
 * goes to `top`, the message above the form.
 */
export function fieldErrors(problem: {
	field?: string;
	detail?: string;
	title: string;
}): Record<string, string> {
	const at = problem.field === 'name' || problem.field === 'portions' ? problem.field : 'top';
	return { [at]: problem.detail ?? problem.title };
}
