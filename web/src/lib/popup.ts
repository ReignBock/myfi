// A popup drops down from under the button that opened it, its right edge on
// the button's. It stays 16px inside both edges of the screen, so it never runs
// off a narrow one. A button too far left for a whole form moves
// the popup to the right, as far as the screen has room.

/** The width of a form in a popup. */
const formWidth = 480;

/** Where a popup opened from button sits, in pixels of the viewport. */
export function popupPosition(
	button: { right: number; bottom: number },
	viewportWidth: number
): { top: number; right: number; maxWidth: number } {
	const room = viewportWidth - 32;
	const maxWidth = Math.min(room, Math.max(button.right - 16, formWidth));
	return {
		top: button.bottom + 4,
		right: Math.max(16, Math.min(viewportWidth - button.right, viewportWidth - 16 - maxWidth)),
		maxWidth
	};
}

/**
 * The top of a popup height tall, moved up from top as far as needed to keep
 * its bottom 8px inside a screen viewportHeight tall, but never above 8px.
 * A fixed popup cannot scroll into view, so one opened near the bottom of
 * the screen goes up instead.
 */
export function fitTop(top: number, height: number, viewportHeight: number): number {
	return Math.max(8, Math.min(top, viewportHeight - height - 8));
}

/** Whether a popup or a dialog is open. What was read meanwhile opens over none. */
export function popupOpen(): boolean {
	return document.querySelector('dialog[open]') !== null;
}

/** Puts a tip under what it describes, centred on it and kept inside the window. */
export function placeTip(from: HTMLElement, tip: HTMLElement): void {
	const gap = 8;
	const r = from.getBoundingClientRect();
	const left = r.left + r.width / 2 - tip.offsetWidth / 2;
	tip.style.left = `${Math.max(gap, Math.min(left, window.innerWidth - tip.offsetWidth - gap))}px`;
	const below = r.bottom + gap;
	tip.style.top =
		below + tip.offsetHeight > window.innerHeight - gap
			? `${Math.max(gap, r.top - gap - tip.offsetHeight)}px`
			: `${below}px`;
}
