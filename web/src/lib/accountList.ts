import type { components } from '#lib/api/schema.d.ts';

type Kind = components['schemas']['AccountKind'];

export type AccountGroup<T> = { title: string; accounts: T[] };

// The Accounts screen's groups, in this order. Checking and savings share
// one group: together they are the cash.
const order: { title: string; kinds: Kind[] }[] = [
	{ title: 'Cash', kinds: ['checking', 'savings'] },
	{ title: 'Credit cards', kinds: ['card'] },
	{ title: 'Loans', kinds: ['loan'] },
	{ title: '0% promotions', kinds: ['promotion'] }
];

/**
 * The shown accounts grouped by kind, empty groups left out. The list keeps
 * the order the API gives inside each group. Hidden accounts are left out:
 * the screen lists the viewer's own under Hidden.
 */
export function accountGroups<T extends { kind: Kind; hidden: boolean }>(
	list: T[]
): AccountGroup<T>[] {
	const shown = list.filter((a) => !a.hidden);
	return order
		.map((g) => ({ title: g.title, accounts: shown.filter((a) => g.kinds.includes(a.kind)) }))
		.filter((g) => g.accounts.length > 0);
}
