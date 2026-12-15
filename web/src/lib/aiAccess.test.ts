import { describe, expect, it } from 'vitest';
import { changesShown, withAccess, withChanges } from './aiAccess';

describe('AI access switches', () => {
	it('shows Allow changes only while AI access is on', () => {
		expect(changesShown({ access: false, changes: false })).toBe(false);
		expect(changesShown({ access: false, changes: true })).toBe(false);
		expect(changesShown({ access: true, changes: false })).toBe(true);
	});

	it('keeps Allow changes when AI access turns off and on again', () => {
		const off = withAccess({ access: true, changes: true }, false);
		expect(off).toEqual({ access: false, changes: true });
		expect(withAccess(off, true)).toEqual({ access: true, changes: true });
	});

	it('sets Allow changes without touching AI access', () => {
		expect(withChanges({ access: true, changes: false }, true)).toEqual({
			access: true,
			changes: true
		});
	});
});
