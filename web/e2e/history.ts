import type { Locator } from '@playwright/test';

/**
 * The history line whose action and name read as start: "Added Groceries".
 * place is the group, account or panel it names, on the History screen, where
 * other tests' changes to the same person show too.
 */
export function changeLine(list: Locator, start: string, place = ''): Locator {
	const words = start.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\s+/g, '\\s+');
	// The time comes first on the line.
	return list
		.getByRole('listitem')
		.filter({ hasText: new RegExp(`^\\s*[\\d:]+(\\s*[AP]M)?\\s*${words}(\\s|$)`) })
		.filter({ hasText: place });
}
