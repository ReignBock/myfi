import { tick } from 'svelte';

const itemsIn = (place: Element) =>
	[...place.querySelectorAll('[data-item]')].filter(
		(x) => x.closest('section, main') === place && !x.closest('dialog')
	);

/**
 * Where the focus goes once an item that waited for the person is gone: the first link
 * or button of the next item of its section, else the section's heading, else the page's
 * title. Call it before the item goes. What it gives moves the focus, unless the focus is
 * somewhere already.
 */
export function focusAfter(item: Element | undefined): () => Promise<void> {
	const place = item?.closest('section, main');
	const items = place ? itemsIn(place) : [];
	const next = item ? items.slice(items.indexOf(item) + 1) : [];
	const headings = [
		...[...(place?.querySelectorAll('h2, h3') ?? [])].filter((h) => !h.closest('dialog')),
		...document.querySelectorAll('main h1')
	];
	return async () => {
		await tick();
		if (document.activeElement && document.activeElement !== document.body) return;
		const control = next
			.find((x) => x.isConnected)
			?.querySelector<HTMLElement>('a[href], button:not(:disabled)');
		const heading = headings.find((h) => h.isConnected) as HTMLElement | undefined;
		if (!control) heading?.setAttribute('tabindex', '-1');
		(control ?? heading)?.focus();
	};
}
