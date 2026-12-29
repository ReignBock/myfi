import { onDestroy, untrack } from 'svelte';
import { navigating } from '$app/state';
import { lateProblem } from './api/client.ts';
import { note } from './notice.svelte.ts';

/**
 * What every form does with an answer that can come late: after its popup closed,
 * another one opened, or the person left. about names what it changes, read
 * once, unless what failed names it. Call it while the component starts.
 */
export function lateAnswers(about: () => string = () => '') {
	const of = untrack(about);
	let here = true;
	onDestroy(() => (here = false));

	/**
	 * Says text in the page's notice when the form is gone, and whether it did. inView is
	 * false when the form is here, but the part of it that would show text is not.
	 */
	function said(text: string, name = of, inView = true): boolean {
		if (here && inView && navigating.to === null) return false;
		note(name ? `${name}: ${text}` : text);
		return true;
	}

	return {
		/** Whether the form still shows. Only then may its answer close its popup. */
		shown: () => here,
		said,
		/** As said, for what failed: its words as the form would say them. */
		lost: (err: unknown, fallback: string, name?: string, inView?: boolean) =>
			said(lateProblem(err, fallback), name, inView)
	};
}
