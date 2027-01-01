import type { BrowserContext, Locator, Page, TestInfo } from '@playwright/test';
import { expect } from '@playwright/test';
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

function escaped(text: string): string {
	return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/** "Actions for <rowName>", the start of a row's "..." menu name, as a pattern. */
function actionsFor(rowName: string): RegExp {
	return new RegExp(`^Actions for ${escaped(rowName)}`);
}

/** "Details for <rowName>", the start of a transaction row's open button, as a pattern. */
function detailsFor(rowName: string): RegExp {
	return new RegExp(`^Details for ${escaped(rowName)}`);
}

/**
 * The table row named "<rowName>..." (a description, or a description and
 * date) by its open button ("Details for", a transaction) or its "..." menu
 * ("Actions for", other tables). Only the row itself: not the full-width row
 * after it, which holds what opens from it.
 */
export function transactionRow(scope: Locator, rowName: string): Locator {
	const page = scope.page();
	return scope.getByRole('row').filter({
		has: page
			.getByRole('button', { name: detailsFor(rowName) })
			.or(page.getByRole('button', { name: actionsFor(rowName) }))
	});
}

/**
 * The full-width row after a table row: what opens from the row (its
 * details, a form, the link picker, comments), its match, and its link
 * lines. Use it only while the row has one; otherwise it is the next row.
 */
export function rowBelow(row: Locator): Locator {
	return row.locator('xpath=following-sibling::tr[1]');
}

/**
 * Opens a transaction row (see transactionRow), if it is not open, and
 * returns what shows under it: its details and its action buttons.
 */
export async function openRow(scope: Locator, rowName: string): Promise<Locator> {
	const button = scope.getByRole('button', { name: detailsFor(rowName) }).first();
	if ((await button.getAttribute('aria-expanded')) !== 'true') await button.click();
	await expect(button).toHaveAttribute('aria-expanded', 'true');
	return rowBelow(transactionRow(scope, rowName).first());
}

/** Opens a table row's "..." menu (see transactionRow) and returns it. */
async function openRowMenu(scope: Locator, rowName: string): Promise<Locator> {
	const label = actionsFor(rowName);
	await scope.getByRole('button', { name: label }).first().click();
	const menu = scope.page().getByRole('dialog', { name: label });
	await menu.waitFor();
	return menu;
}

/**
 * Runs one of a table row's actions, named "<rowName>..." (a description,
 * or a description and date): a transaction row opens and the action's
 * button under it is clicked; another table's row opens its "..." menu and
 * the action is clicked there.
 */
export async function rowAction(scope: Locator, rowName: string, action: string): Promise<void> {
	const details = scope.getByRole('button', { name: detailsFor(rowName) });
	// Wait for the row, so a list still loading does not look like another table.
	await details
		.or(scope.getByRole('button', { name: actionsFor(rowName) }))
		.first()
		.waitFor();
	if ((await details.count()) > 0) {
		const below = await openRow(scope, rowName);
		await below
			.getByRole('group', { name: 'Actions' })
			.getByRole('button', { name: action, exact: true })
			.click();
		return;
	}
	const menu = await openRowMenu(scope, rowName);
	await menu.getByRole('button', { name: action, exact: true }).click();
}

const monthNames = [
	'Jan',
	'Feb',
	'Mar',
	'Apr',
	'May',
	'Jun',
	'Jul',
	'Aug',
	'Sep',
	'Oct',
	'Nov',
	'Dec'
];

/** "2026-12-01" as the page shows it with its year: "Dec 1, 2026". */
export function longDay(d: string): string {
	const [, m, day] = d.split('-').map(Number) as [number, number, number];
	return `${monthNames[m - 1]} ${day}, ${d.slice(0, 4)}`;
}

/** Follows a link inside the app, also while a dialog is open. */
export async function follow(page: Page, path: string) {
	await page.evaluate((href) => {
		const a = document.createElement('a');
		a.href = href;
		document.body.append(a);
		a.click();
		a.remove();
	}, path);
}

/**
 * Turns on what hold needs. A context's first route turns interception on, and a
 * request sent at that moment can slip past it, so this runs before the page and
 * its service worker load.
 */
export async function readyToHold(context: BrowserContext): Promise<void> {
	await context.route('**/no-such-request', (route) => route.abort());
}

/**
 * Holds the answer of one request until release is called. The server has made
 * the change by then, unless the request fails.
 */
export async function hold(page: Page, method: string, path: RegExp, fails = false) {
	let free = () => {};
	let arrived = () => {};
	const freed = new Promise<void>((done) => (free = done));
	const answered = new Promise<void>((done) => (arrived = done));
	await page.context().route(path, async (route) => {
		if (route.request().method() !== method) return route.fallback();
		const response = fails ? undefined : await route.fetch();
		arrived();
		await freed;
		await route.fulfill(response ? { response } : { status: 500 });
	});
	return {
		/** Waits until the server has answered. */
		answered,
		/** Lets the page have the answer, and waits until it does. */
		async release() {
			const got = page.waitForResponse(
				(r) => path.test(r.url()) && r.request().method() === method
			);
			free();
			await (await got).finished();
		}
	};
}
