// Percentages in a form: what each person's field shows, the checks, and the
// request. They stay text until they are parsed into basis points.

import type { components } from './api/schema';
import { formatBp, parsePercent } from './money.ts';

type BillType = components['schemas']['BillType'];
type Portion = components['schemas']['Portion'];
type SplitEntry = components['schemas']['SplitEntry'];
type Member = { id: number; name: string };

/**
 * One person's percentage as typed. former holds the name of someone who is
 * no longer in the group: their row is read-only.
 */
export type PortionText = { personId: number; percent: string; former?: string };

/** Active types, most used first, then by name, as the server orders them. */
export function activeTypes(types: BillType[]): BillType[] {
	return types
		.filter((t) => !t.archived)
		.sort((a, b) => b.useCount - a.useCount || a.name.localeCompare(b.name));
}

/** The types a form offers. own is the one it has now, which may stay when it is archived. */
export function typeChoices(
	types: BillType[],
	own: number | null | undefined
): { id: number; label: string }[] {
	const list = activeTypes(types).map((t) => ({ id: t.id, label: t.name }));
	const kept = types.find((t) => t.id === own);
	if (kept?.archived) list.push({ id: kept.id, label: `${kept.name} (archived)` });
	return list;
}

/** Percentages as text, one for each member. Someone they do not name gets 0. */
export function portionTexts(portions: Portion[], members: { id: number }[]): PortionText[] {
	return members.map((m) => {
		const bp = portions.find((p) => p.personId === m.id)?.bp ?? 0;
		return { personId: m.id, percent: formatBp(bp).slice(0, -1) };
	});
}

/** A type's percentages as text, one for each member. */
export function typePortions(type: BillType | undefined, members: { id: number }[]): PortionText[] {
	return portionTexts(type?.portions ?? [], members);
}

/** The sum of the readable percentages, in basis points. */
export function portionsTotal(portions: PortionText[]): number {
	let total = 0;
	for (const p of portions) {
		const r = parsePercent(p.percent);
		if ('bp' in r) total += r.bp;
	}
	return total;
}

/** The problems, by field: portion-<personId> for one percentage, and portions. */
export function portionErrors(portions: PortionText[]): Record<string, string> {
	const errors: Record<string, string> = {};
	for (const p of portions) {
		const r = parsePercent(p.percent);
		if ('error' in r) errors[`portion-${p.personId}`] = r.error;
	}
	if (Object.keys(errors).length === 0 && portionsTotal(portions) !== 10000)
		errors.portions = 'The percentages must add up to 100%.';
	return errors;
}

export function portionsInput(portions: PortionText[]): Portion[] {
	return portions.map((p) => {
		const r = parsePercent(p.percent);
		return { personId: p.personId, bp: 'bp' in r ? r.bp : 0 };
	});
}

/** The rows without anyone who left: a new split is only for current members. */
export function currentPortions(portions: PortionText[]): PortionText[] {
	return portions.filter((p) => !p.former);
}

/** Whether percentages differ from the bill type's. */
export function splitChanged(own: Portion[], type: BillType | undefined): boolean {
	const key = (ps: Portion[]) =>
		ps
			.filter((p) => p.bp > 0)
			.map((p) => `${p.personId}:${p.bp}`)
			.sort()
			.join(',');
	return !!type && key(own) !== key(type.portions);
}

/** How one payment of a group is split, in a form. */
export type EntrySplitState = {
	billTypeId: number | null;
	payerId: number | null;
	portions: PortionText[];
};

/**
 * members are the current ones of the entry's group. Someone in the split who
 * left keeps a row with their name from people, until a percentage is typed.
 */
export function entrySplit(
	entry: Pick<SplitEntry, 'billTypeId' | 'payerId' | 'portions'> | undefined,
	members: { id: number }[],
	people: Member[]
): EntrySplitState {
	if (!entry) return { billTypeId: null, payerId: null, portions: [] };
	const former = entry.portions
		.filter((p) => p.bp > 0 && !members.some((m) => m.id === p.personId))
		.map((p) => ({
			personId: p.personId,
			percent: formatBp(p.bp).slice(0, -1),
			former: people.find((x) => x.id === p.personId)?.name ?? 'Someone'
		}));
	return {
		billTypeId: entry.billTypeId,
		payerId: entry.payerId,
		portions: [...portionTexts(entry.portions, members), ...former]
	};
}

function portionsChanged(f: EntrySplitState, was: EntrySplitState): boolean {
	if (f.portions.length !== was.portions.length) return true;
	return f.portions.some((p, i) => p.percent.trim() !== was.portions[i]?.percent);
}

/** The problems of the percentages that changed. */
export function entrySplitErrors(f: EntrySplitState, was: EntrySplitState): Record<string, string> {
	return portionsChanged(f, was) || f.billTypeId !== was.billTypeId
		? portionErrors(f.portions)
		: {};
}

/**
 * Only what the person changed. Another type goes with the percentages that the
 * form shows for it.
 */
export function entrySplitInput(
	f: EntrySplitState,
	was: EntrySplitState
): { billTypeId?: number; payerId?: number; portions?: Portion[] } {
	const typed = f.billTypeId !== was.billTypeId;
	return {
		...(typed && f.billTypeId != null ? { billTypeId: f.billTypeId } : {}),
		...(f.payerId !== was.payerId && f.payerId != null ? { payerId: f.payerId } : {}),
		...(typed || portionsChanged(f, was) ? { portions: portionsInput(f.portions) } : {})
	};
}
