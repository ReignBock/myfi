// What a tag means, shown when a person hovers, focuses or taps it. General
// words, the same on every screen: a tag without an entry has no tip.

import type { HelpPart } from './account';

const about: Record<string, string> = {
	Automatic:
		'myFi made this link on its own, because the transaction fit. You can undo it from the transaction.',
	Expected:
		'An amount you expect on this date. It has not happened yet, and myFi counts it in your plans.'
};

/** The tip for a tag, or null when the tag has none. */
export function tagHelp(tag: string): HelpPart[] | null {
	const text = about[tag];
	return text ? [{ text }] : null;
}
