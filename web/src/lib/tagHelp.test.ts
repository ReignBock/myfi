import { describe, expect, it } from 'vitest';
import { tagHelp } from './tagHelp';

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
				text: 'An amount you expect on this date. It has not happened yet, and myFi counts it in your plans.'
			}
		]);
	});

	it('has nothing for other tags', () => {
		expect(tagHelp('Pending')).toBeNull();
	});
});
