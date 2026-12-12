import type { Page } from '@playwright/test';
import { providerURL } from './constants';

export type TestUser = 'Jordan' | 'Casey' | 'Riley' | 'Sam' | 'Admin Avery' | 'Outsider';

/**
 * Signs in through the fake provider as the given user. It starts at the
 * sign-in address (with the return path, when given), clicks the user's link
 * on the provider's page, and waits for the page the app sends the user to:
 * the return path, or the landing redirect (splits, admin, or no access).
 */
export async function signIn(page: Page, user: TestUser, returnTo?: string): Promise<void> {
	const login = returnTo ? `/auth/login?return=${encodeURIComponent(returnTo)}` : '/auth/login';
	await page.goto(login);
	await page.getByRole('link', { name: user, exact: true }).click();
	await page.waitForURL((url) => {
		if (url.origin === providerURL) return false;
		if (url.pathname.startsWith('/auth')) return false;
		return returnTo ? true : url.pathname !== '/';
	});
}
