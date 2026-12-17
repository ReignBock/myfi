import { describe, expect, it } from 'vitest';
import { accountGroups } from './accountList.ts';

type Kind = 'checking' | 'savings' | 'card' | 'loan' | 'promotion';
const a = (id: number, kind: Kind, hidden = false) => ({ id, kind, hidden });

describe('accountGroups', () => {
	it('groups by kind in a fixed order, keeping the list order inside', () => {
		const groups = accountGroups([
			a(1, 'loan'),
			a(2, 'savings'),
			a(3, 'card'),
			a(4, 'checking'),
			a(5, 'promotion')
		]);
		expect(groups.map((g) => g.title)).toEqual(['Cash', 'Credit cards', 'Loans', '0% promotions']);
		expect(groups[0]!.accounts.map((x) => x.id)).toEqual([2, 4]);
	});

	it('leaves out empty groups and hidden accounts', () => {
		const groups = accountGroups([a(1, 'checking'), a(2, 'card', true)]);
		expect(groups).toEqual([{ title: 'Cash', accounts: [a(1, 'checking')] }]);
	});

	it('is empty with no accounts', () => {
		expect(accountGroups([])).toEqual([]);
	});
});
