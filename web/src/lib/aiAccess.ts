import type { components } from '#lib/api/schema.d.ts';

export type AiAccess = components['schemas']['AiAccess'];

/** The switches after the person sets Allow AI access. Allow changes keeps its value. */
export function withAccess(current: AiAccess, on: boolean): AiAccess {
	return { access: on, changes: current.changes };
}

/** The switches after the person sets Allow changes. */
export function withChanges(current: AiAccess, on: boolean): AiAccess {
	return { access: current.access, changes: on };
}

/** Allow changes shows only while Allow AI access is on. */
export function changesShown(current: AiAccess): boolean {
	return current.access;
}
