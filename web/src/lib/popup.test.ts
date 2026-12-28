import { describe, expect, it } from 'vitest';
import { fitTop, popupPosition } from './popup';

describe('popupPosition', () => {
	it('drops from under the button, right edges lined up, within the room left of it', () => {
		expect(popupPosition({ right: 374, bottom: 60 }, 390)).toEqual({
			top: 64,
			right: 16,
			maxWidth: 358
		});
		expect(popupPosition({ right: 1880, bottom: 70 }, 1920)).toEqual({
			top: 74,
			right: 40,
			maxWidth: 1864
		});
	});

	it('takes the width of a phone when its button sits at the left', () => {
		for (const right of [82, 232])
			expect(popupPosition({ right, bottom: 60 }, 320)).toEqual({
				top: 64,
				right: 16,
				maxWidth: 288
			});
	});

	it('keeps room for a whole form beside a button near the left of a wide screen', () => {
		expect(popupPosition({ right: 300, bottom: 60 }, 1920)).toEqual({
			top: 64,
			right: 1424,
			maxWidth: 480
		});
	});

	it('keeps its margins when its button reaches past the right edge', () => {
		for (const right of [310, 340, 900])
			expect(popupPosition({ right, bottom: 60 }, 320)).toEqual({
				top: 64,
				right: 16,
				maxWidth: 288
			});
	});
});

describe('fitTop', () => {
	it('keeps a popup under its button when it fits', () => {
		expect(fitTop(100, 300, 800)).toBe(100);
	});
	it('moves a popup up so its bottom stays 8px inside the screen', () => {
		expect(fitTop(700, 300, 800)).toBe(492);
	});
	it('never moves a popup above 8px from the top', () => {
		expect(fitTop(700, 900, 800)).toBe(8);
	});
});
