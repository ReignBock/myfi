import type { Browser, Page, TestInfo } from '@playwright/test';
import { themes } from '../src/lib/tokens';
import { expect, test } from './fixtures';
import { signIn } from './helpers';
import {
	addBill,
	addMonthlyBill,
	closeSeeds,
	monthBefore,
	monthName,
	ok,
	origin,
	seedGroup,
	type Seed
} from './seed';

test.afterEach(closeSeeds);

/**
 * A worked example in this month: Jordan pays the 5,000 mortgage
 * and a 212 electric bill (expected 180, from a monthly bill); Casey pays a
 * 10,000 contractor; all 50/50.
 */
async function seedExampleMonth(
	page: Page,
	browser: Browser,
	info: TestInfo,
	name: string
): Promise<Seed> {
	const s = await seedGroup(page, browser, info, name);
	const jordan = page.request;
	const month = s.today.slice(0, 7);
	const electric = await addMonthlyBill(jordan, s, 'Electric', s.jordanId, 18000, month);
	await ok(
		await jordan.patch(`/api/v1/bills/${electric.id}/dues/${month}-01`, {
			headers: origin,
			data: { actualCents: 21200, comment: 'Rate went up this month' }
		})
	);
	await addBill(jordan, s, 'Mortgage', s.jordanId, 500000, s.today);
	await addBill(jordan, s, 'Contractor', s.caseyId, 1000000, s.today);
	return s;
}

test('shows who pays whom for the month', async ({ page, browser }, info) => {
	const s = await seedExampleMonth(page, browser, info, 'Example');
	const month = s.today.slice(0, 7);
	await page.goto(`/splits?group=${s.groupId}`);

	await expect(page).toHaveURL(new RegExp(`/splits\\?group=${s.groupId}&month=${month}$`));
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
	await expect(page.getByText('Jordan pays Casey $2,394')).toBeVisible();
	const shares = page.getByRole('region', { name: `To settle ${monthName(month)}` });
	await expect(shares.getByRole('row', { name: 'Jordan $5,212 $7,606' })).toBeVisible();
	await expect(shares.getByRole('row', { name: 'Casey $10,000 $7,606' })).toBeVisible();
	await expect(
		page.getByRole('button', { name: `Mark ${monthName(month)} settled` })
	).toBeEnabled();
	for (const name of ['Mortgage', 'Electric', 'Contractor']) {
		await expect(page.getByRole('link', { name }).filter({ visible: true })).toHaveCount(1);
	}
	await expect(
		page.getByRole('link', { name: 'Mortgage' }).filter({ visible: true })
	).toHaveAttribute('href', new RegExp(`^/bills/\\d+\\?due=${month}-\\d\\d$`));

	// The person is in other groups too, so Splits lists each one under it,
	// open, with this one marked.
	if (!info.project.name.startsWith('phone')) {
		await expect(
			page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: s.name })
		).toHaveAttribute('aria-current', 'page');
	}
});

test('difference and comment shown in attention color', async ({ page, browser }, info) => {
	const s = await seedExampleMonth(page, browser, info, 'Colors');
	await page.goto(`/splits?group=${s.groupId}`);

	const theme = info.project.name.endsWith('dark') ? themes.dark : themes.light;
	const n = parseInt(theme.attention.slice(1), 16);
	const attention = `rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`;

	const diff = page.getByText('+$32', { exact: true }).filter({ visible: true });
	await expect(diff).toHaveCount(1);
	await expect(diff).toHaveCSS('color', attention);
	const comment = page.getByText('Rate went up this month').filter({ visible: true });
	await expect(comment).toHaveCount(1);
	await expect(comment).toHaveCSS('border-left-color', attention);
	await expect(page.getByText('$180', { exact: false }).filter({ visible: true })).toHaveCount(1);
});

test('settle moves overdue bills and locks the month', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Settle');
	const jordan = page.request;
	const thisMonth = s.today.slice(0, 7);
	const last = monthBefore(s.today);
	// A paid bill and a monthly bill in last month: last month's expected bill is
	// dated the 1st of last month, so it is overdue on every day.
	await addBill(jordan, s, 'Groceries', s.jordanId, 10000, `${last}-15`);
	await addMonthlyBill(jordan, s, 'Water', s.caseyId, 4000, last);

	await page.goto(`/splits?group=${s.groupId}`);
	await expect(page).toHaveURL(new RegExp(`month=${last}$`));
	await expect(page.getByText('Overdue').filter({ visible: true })).toHaveCount(1);

	const open = page.getByRole('button', { name: `Mark ${monthName(last)} settled` });
	await open.click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();
	await expect(dialog.getByText(`These move to ${monthName(thisMonth)}`)).toBeVisible();
	await expect(dialog.getByText('Water')).toBeVisible();
	await expect(dialog.getByText('Casey pays Jordan $50')).toBeVisible();

	// Escape closes it and focus goes back to the button.
	await page.keyboard.press('Escape');
	await expect(dialog).toBeHidden();
	await expect(open).toBeFocused();

	await open.click();
	await dialog.getByRole('button', { name: 'Settle' }).click();
	await expect(page.getByText(`${monthName(last)} is settled`)).toBeVisible();
	await expect(page.getByText('Casey paid Jordan $50')).toBeVisible();
	await expect(page.getByRole('button', { name: `Mark ${monthName(last)} settled` })).toHaveCount(
		0
	);
	await expect(page.getByRole('link', { name: 'Add bill' })).toHaveCount(0);
	await expect(page.getByText('Water')).toHaveCount(0);

	// The month picker opens this month, which now holds both Water bills.
	await page.getByRole('button', { name: /Choose a month/ }).click();
	await page
		.getByRole('button', { name: `${monthName(thisMonth)} ${thisMonth.slice(0, 4)}` })
		.click();
	await expect(page).toHaveURL(new RegExp(`month=${thisMonth}$`));
	await expect(page.getByRole('link', { name: 'Water' }).filter({ visible: true })).toHaveCount(2);
});

test('the server says which month overdue bills move to', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Move month');
	const last = monthBefore(s.today);
	await addMonthlyBill(page.request, s, 'Water', s.caseyId, 4000, last);
	await page.context().route(`**/api/v1/groups/${s.groupId}/months/${last}`, async (route) => {
		const response = await route.fetch();
		const json = { ...((await response.json()) as object), moveTo: '2031-05' };
		await route.fulfill({ response, json });
	});
	await page.goto(`/splits?group=${s.groupId}&month=${last}`);
	await page.getByRole('button', { name: `Mark ${monthName(last)} settled` }).click();
	await expect(page.getByRole('dialog').getByText('These move to May')).toBeVisible();
});

test('stale settle shows the changed message', async ({ page, browser }, info) => {
	const s = await seedExampleMonth(page, browser, info, 'Stale');
	const month = s.today.slice(0, 7);
	await page.goto(`/splits?group=${s.groupId}`);
	await expect(page.getByText('Jordan pays Casey $2,394')).toBeVisible();

	await addBill(s.casey, s, 'Paint', s.caseyId, 2000, s.today);

	await page.getByRole('button', { name: `Mark ${monthName(month)} settled` }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Settle' }).click();
	await expect(page.getByText('Something changed. Check the new amounts.')).toBeVisible();
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(page.getByText('Jordan pays Casey $2,404')).toBeVisible();
	await expect(page.getByText(`To settle ${monthName(month)}`)).toBeVisible();
});

test('an unknown group falls back to the first group with a notice', async ({ page }) => {
	await signIn(page, 'Jordan', '/profile');
	await ok(
		await page.request.post('/api/v1/groups', {
			headers: origin,
			data: { name: `Fallback ${test.info().project.name}` }
		})
	);
	await page.goto('/splits?group=999999999');
	await expect(page).toHaveURL(/\/splits\?group=\d+&month=\d{4}-\d{2}$/);
	expect(new URL(page.url()).searchParams.get('group')).not.toBe('999999999');
	await expect(page.getByText(/^That group is not available\. This shows .+\.$/)).toBeVisible();
	// The header names the group shown.
	await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
});

// page.route does not see requests the service worker answers, so tests that
// fake the network keep the worker out.
test.describe('with a faked network', () => {
	test.use({ serviceWorkers: 'block' });

	test('skeleton shows while loading', async ({ page, browser }, info) => {
		const s = await seedExampleMonth(page, browser, info, 'Skeleton');
		let release: () => void = () => {};
		const held = new Promise<void>((r) => (release = r));
		await page.route(/\/api\/v1\/groups\/\d+\/months\/\d{4}-\d{2}$/, async (route) => {
			await held;
			await route.continue();
		});
		await page.goto(`/splits?group=${s.groupId}`);
		await expect(page.getByRole('status', { name: 'Loading' })).toBeVisible();
		await expect(page.getByText('Jordan pays Casey $2,394')).toHaveCount(0);
		release();
		await expect(page.getByText('Jordan pays Casey $2,394')).toBeVisible();
		await expect(page.getByRole('status', { name: 'Loading' })).toHaveCount(0);
	});

	test('groups that fail to load offer Try again', async ({ page }) => {
		await signIn(page, 'Jordan', '/profile');
		await page.route('**/api/v1/groups', (route) =>
			route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"title":"x"}' })
		);
		await page.goto('/splits');
		const main = page.getByRole('main');
		await expect(main.getByText('Groups could not be loaded.')).toBeVisible();
		await expect(main.getByText('No groups yet.')).toHaveCount(0);

		await page.unroute('**/api/v1/groups');
		await main.getByRole('button', { name: 'Try again' }).click();
		await expect(main.getByText('Groups could not be loaded.')).toHaveCount(0);
		await expect(page).toHaveURL(/\/splits\?group=\d+&month=\d{4}-\d{2}$/);
	});
});
