import type { Page, TestInfo } from '@playwright/test';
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

/**
 * Signs in as someone new: a family member made up for one test, so a test
 * that owns per-person data (a bank connection, finance days) never meets
 * another project's. The name carries the project and the retry, as
 * seedGroup's group names do.
 */
export async function signInNew(page: Page, info: TestInfo, name: string): Promise<string> {
	const full = `${name} ${info.project.name}${info.retry ? ` retry ${info.retry}` : ''}`;
	await page.goto('/auth/login?return=%2Fprofile');
	await page.getByLabel('Name').fill(full);
	await page.getByRole('button', { name: 'Sign in as someone new' }).click();
	await page.waitForURL((url) => url.origin !== providerURL && url.pathname === '/profile');
	return full;
}

/**
 * Opens path once the service worker controls the page, so its API answers
 * pass through the worker and are saved on the device.
 */
export async function openControlled(page: Page, path: string): Promise<void> {
	await page.goto(path);
	await page.evaluate(async () => {
		await navigator.serviceWorker.ready;
	});
	// A page loaded after the worker is active is always under its control.
	await page.goto(path);
	if (!(await page.evaluate(() => navigator.serviceWorker.controller !== null))) {
		throw new Error('The service worker does not control the page');
	}
}
