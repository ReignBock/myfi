import { describe, expect, it } from 'vitest';
import { linkHelp, toneHelp, tagHelp } from './tagHelp';

describe('tagHelp', () => {
	it('says why a link is Automatic', () => {
		expect(tagHelp('Automatic')).toEqual([
			{
				text: 'myFi made this link on its own, because the transaction fit. You can undo it from the transaction.'
			}
		]);
	});

	it('says what Expected means', () => {
		expect(tagHelp('Expected')).toEqual([
			{
				text: 'An amount you expect on this date. It has not happened yet, so the balance does not include it.'
			}
		]);
	});

	it('says what every other tag word means', () => {
		const said = (t: string) => tagHelp(t)?.[0]?.text;
		expect(said('Pending')).toBe(
			'The bank has not posted this transaction yet. Its amount can still change.'
		);
		expect(said('Interest')).toBe('This transaction counts as interest earned on the account.');
		expect(said('Estimate')).toBe('myFi worked out this amount. It is not final and can change.');
		expect(said('Access removed')).toBe(
			'This person is signed out and cannot sign in. Their bills and history stay.'
		);
	});

	it('has nothing for an unknown word', () => {
		expect(tagHelp('Something else')).toBeNull();
	});
});

describe('toneHelp', () => {
	it('says what each kind of account tag means', () => {
		const said = (t: Parameters<typeof toneHelp>[0]) => toneHelp(t)?.[0]?.text;
		expect(said('kind')).toBe('The kind of account. myFi shows the figures that fit it.');
		expect(said('bank')).toBe('The bank myFi syncs this account from.');
		expect(said('synced')).toBe(
			"myFi reads this account's balance and transactions from the bank."
		);
		expect(said('manual')).toBe(
			'myFi does not sync this account. Its transactions are added manually.'
		);
		expect(said('shared')).toBe('Another person owns this account and shared it with you.');
		expect(said('currency')).toBe('This account is in another currency, so it counts in no total.');
		expect(said('hidden')).toBe('Only you see this account, and it counts in no total.');
		expect(said('estimate')).toBe('myFi worked out this amount. It is not final and can change.');
	});
});

describe('linkHelp', () => {
	it('says what each kind of link means', () => {
		const said = (k: Parameters<typeof linkHelp>[0]) => linkHelp(k)[0]?.text;
		expect(said('bill')).toBe('This transaction pays a bill. The bill takes its amount.');
		expect(said('split')).toBe(
			'A group splits this transaction. It counts in a month of the group.'
		);
		expect(said('payment')).toBe(
			'This transaction pays a card, loan or promotion. It counts toward the amount due.'
		);
		expect(said('transfer')).toBe(
			'This transaction and one on another account are the same money, moved between them.'
		);
		expect(said('expected')).toBe(
			'This transaction was planned: it is linked to an expected transaction. myFi compares what was paid with what you expected.'
		);
		expect(said('pay')).toBe(
			'This deposit is pay you set up on the finance day screen. It counts toward the finance day of its pay date.'
		);
	});
});
