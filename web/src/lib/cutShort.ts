import type { Attachment } from 'svelte/attachments';

/**
 * Says whether a select has no room for text, the option it shows, at each new
 * size. A copy as wide as the text needs has the browser's own room for the arrow.
 */
export function cutShort(
	text: string | null,
	say: (cut: boolean) => void
): Attachment<HTMLSelectElement> {
	return (select) => {
		const seen = new ResizeObserver(() => {
			const copy = select.cloneNode() as HTMLSelectElement;
			copy.removeAttribute('id');
			copy.append(new Option(text ?? ''));
			Object.assign(copy.style, {
				position: 'absolute',
				width: 'max-content',
				maxWidth: 'none',
				visibility: 'hidden'
			});
			select.after(copy);
			say(copy.offsetWidth > select.offsetWidth);
			copy.remove();
		});
		seen.observe(select);
		return () => seen.disconnect();
	};
}
