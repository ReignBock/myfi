import { test as base, expect, type ConsoleMessage } from '@playwright/test';

export { expect };

// Chromium logs every HTTP error answer as a console error. API and sign-in
// answers are the app's business, and tests assert them directly. Any other
// failed load, such as a missing asset, still counts.
function isAPIAnswer(msg: ConsoleMessage): boolean {
	if (!msg.text().startsWith('Failed to load resource')) return false;
	const path = new URL(msg.location().url, 'http://localhost').pathname;
	return /^\/(api|auth)(\/|$)/.test(path);
}

/**
 * The test every spec uses. It fails a test when the page logs a console
 * error or throws, such as a Content Security Policy violation, anywhere in
 * the test.
 */
export const test = base.extend({
	page: async ({ page }, use) => {
		const errors: string[] = [];
		page.on('console', (msg) => {
			if (msg.type() === 'error' && !isAPIAnswer(msg)) errors.push(msg.text());
		});
		page.on('pageerror', (err) => errors.push(err.message));
		await use(page);
		expect(errors, 'console errors and uncaught exceptions').toEqual([]);
	}
});
