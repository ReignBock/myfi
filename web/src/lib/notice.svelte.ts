// What a screen says once about something that does not show there, such as a save
// that failed after its form went away, or a bill that is deleted. Notice, at the top
// of every page, says it.
export type NoticeLine = {
	/** What the line is about. A newer line about the same takes its place. */
	key: string;
	text: string;
};

export const notice = $state<{ lines: NoticeLine[] }>({ lines: [] });

/** The lines with one more, without an older one about the same. */
export function withLine(lines: NoticeLine[], line: NoticeLine): NoticeLine[] {
	return [...lines.filter((l) => l.key !== line.key), line];
}

/** Leaves a line for the screen that shows, or the next one on the way to another. */
export function note(text: string, key = text) {
	notice.lines = withLine(notice.lines, { key, text });
}

/** Leaves a line about a bill, which has one line: the last. */
export function noteBill(bill: number, text: string) {
	note(text, `bill:${bill}`);
}
