import { onDestroy } from 'svelte';
import { navigating } from '$app/state';

/**
 * Says whether the screen that calls it still shows and the person is not on
 * their way to another. An answer that comes late asks it before it sends them
 * somewhere. Call it while the component starts.
 */
export function onScreen(): () => boolean {
	let here = true;
	onDestroy(() => (here = false));
	return () => here && navigating.to === null;
}
