import { describe, expect, it } from 'vitest';
import { popupPosition } from './popup';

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
});
