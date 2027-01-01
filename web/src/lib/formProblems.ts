import { tick } from 'svelte';

const marks = '[aria-invalid="true"], [data-problem]';

/**
 * Moves the focus to a form's first problem. problems are by field, with top for
 * the whole form. Returns the text of one whose field does not show, for the form
 * to put on top: a refusal is never silent.
 */
export async function focusProblem(
	form: HTMLElement | undefined,
	problems: Record<string, string>
): Promise<string | undefined> {
	await tick();
	const at = form?.querySelector<HTMLElement>(marks);
	if (!at) return Object.values(problems)[0];
	at.focus();
	return undefined;
}
