// What Bills or a bill's page says once about bills that do not show there, such as
// one that is deleted, or one whose save failed after the person left it. BillNotice
// says it.
export type BillLine = { bill: number; text: string };

export const billNotice = $state<{ lines: BillLine[] }>({ lines: [] });

/** The lines with one more. A bill has one line: the last. */
export function withLine(lines: BillLine[], line: BillLine): BillLine[] {
	return [...lines.filter((l) => l.bill !== line.bill), line];
}

/** Leaves a line about a bill for the screen that shows, or the next one that says it. */
export function noteBill(bill: number, text: string) {
	billNotice.lines = withLine(billNotice.lines, { bill, text });
}
