// A popup drops down from under the button that opened it, its right edge on
// the button's. Its width stops 16px short of the screen's left edge, so it
// never runs off a narrow screen. A button too far left for a whole form moves
// the popup to the right, as far as the screen has room.

/** The width of a form in a popup. */
const formWidth = 480;

/** Where a popup opened from button sits, in pixels of the viewport. */
export function popupPosition(
	button: { right: number; bottom: number },
	viewportWidth: number
): { top: number; right: number; maxWidth: number } {
	const maxWidth = Math.max(button.right - 16, Math.min(formWidth, viewportWidth - 32));
	return {
		top: button.bottom + 4,
		right: Math.min(viewportWidth - button.right, viewportWidth - 16 - maxWidth),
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
