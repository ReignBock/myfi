// The group last shown on Splits, kept for the tab session. A form that splits
// a bill starts with that group.
const key = 'myfi.lastGroup';

/** The last group shown on Splits, as stored, or null. */
export function loadLastGroup(): number | null {
	try {
		const id = parseInt(sessionStorage.getItem(key) ?? '', 10);
		return Number.isInteger(id) && id > 0 ? id : null;
	} catch {
		return null;
	}
}

/** Records the group Splits shows. */
export function saveLastGroup(id: number): void {
	try {
		sessionStorage.setItem(key, String(id));
	} catch {
		// Storage is blocked: a form then starts with the first group.
	}
}
