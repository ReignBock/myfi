import { tick } from 'svelte';

const marks = '[aria-invalid="true"], [data-problem]';

/**
 * Moves the focus to a form's first problem. Returns the text of one whose field
 * does not show.
 */
async function focusProblem(
	form: HTMLElement | undefined,
	problems: Record<string, string>
): Promise<string | undefined> {
	await tick();
	const at = form?.querySelector<HTMLElement>(marks);
	if (!at) return Object.values(problems)[0];
	at.focus();
	return undefined;
}

/**
 * Moves the focus to a form's first problem. problems are by field, with top for
 * the whole form. One whose field does not show goes on top, through set: a refusal
 * is never silent.
 */
export async function showProblems(
	form: HTMLElement | undefined,
	problems: Record<string, string>,
	set: (problems: Record<string, string>) => void
): Promise<void> {
	const text = await focusProblem(form, problems);
	if (text === undefined || problems.top) return;
	const onTop = { ...problems, top: text };
	set(onTop);
	await focusProblem(form, onTop);
}
