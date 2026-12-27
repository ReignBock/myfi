import type { APIRequestContext } from '@playwright/test';
import { expect, test } from './fixtures';
import { rowAction, signInNew } from './helpers';
import { changeLine } from './history';
import { ok, origin } from './seed';

// Each test signs in as a person of its own. Dates are far ahead, so what the
// page shows does not depend on the day the tests run.

async function checking(request: APIRequestContext, name: string): Promise<number> {
	const { today } = await ok<{ today: string }>(await request.get('/api/v1/me'));
	const made = await ok<{ id: number }>(
		await request.post('/api/v1/accounts', {
			headers: origin,
			data: { name, kind: 'checking', startingBalanceCents: 100000, startingOn: today }
		})
	);
	return made.id;
}

test('income is added, moved off a weekend, edited and removed', async ({ page }, info) => {
	await signInNew(page, info, 'Income');
	await checking(page.request, 'Income checking');

	// From the sidebar, or the top bar's menu on a phone.
	await page.goto('/overview');
	if (info.project.name.startsWith('phone')) {
		await page.getByRole('button', { name: 'Your menu' }).click();
		await page.getByRole('link', { name: 'Income', exact: true }).click();
	} else {
		await page
			.getByRole('navigation', { name: 'Main' })
			.getByRole('link', { name: 'Income', exact: true })
			.click();
	}
	await expect(page).toHaveURL(/\/income$/);
	await expect(page.getByText('No income yet.')).toBeVisible();
	await page.getByRole('button', { name: 'About Income', exact: true }).click();
	await expect(page.getByRole('tooltip').filter({ hasText: 'Income that repeats' })).toBeVisible();
	await page.keyboard.press('Escape');

	// Feb 6, 2050 is a Sunday.
	await page.getByRole('button', { name: 'Add income', exact: true }).click();
	const add = page.getByRole('dialog', { name: 'Add income' });
	await add.getByLabel('Name', { exact: true }).fill('Salary');
	await add.getByLabel('Each payment').fill('2500');
	await add.getByLabel('First pay date').fill('2050-02-06');
	const closed = add.getByLabel('On a weekend or holiday', { exact: true });
	await expect(closed).toHaveValue('before');
	const dates = add.getByRole('table');
	await expect(dates.getByRole('row').nth(1)).toContainText('Feb 4, 2050');
	await expect(dates.getByRole('row').nth(1)).toContainText('Moved from Feb 6, 2050');
	await expect(dates.getByRole('row')).toHaveCount(4);
	await closed.selectOption('after');
	await expect(dates.getByRole('row').nth(1)).toContainText('Feb 7, 2050');
	await closed.selectOption('before');
	await add.getByRole('button', { name: 'Add income' }).click();
	await expect(add).toBeHidden();

	const row = page.locator('main').getByRole('row').filter({ hasText: 'Salary' });
	await expect(row).toContainText('Feb 4, 2050');
	await expect(row).toContainText('Moved from Feb 6, 2050');
	await expect(row).toContainText('$2,500');
	const next = page.getByRole('listitem').filter({ hasText: 'Next pay' });
	await expect(next).toContainText('$2,500.00');

	await rowAction(page.locator('main'), 'Salary', 'Edit');
	const edit = page.getByRole('dialog', { name: 'Edit income' });
	await edit.getByLabel('On a weekend or holiday', { exact: true }).selectOption('keep');
	await edit.getByRole('button', { name: 'Save income' }).click();
	await expect(edit).toBeHidden();
	await expect(row).toContainText('Feb 6, 2050');
	await expect(row).not.toContainText('Moved from');

	await page.getByRole('button', { name: 'Income menu' }).click();
	await page
		.getByRole('dialog', { name: 'Income menu' })
		.getByRole('button', { name: 'History' })
		.click();
	const history = page.getByRole('dialog', { name: 'Income history' });
	await expect(changeLine(history, 'Added Salary')).toBeVisible();
	await expect(changeLine(history, 'Changed Salary')).toContainText('Keep the date');
	await page.keyboard.press('Escape');

	await rowAction(page.locator('main'), 'Salary', 'Remove');
	await page
		.getByRole('dialog', { name: 'Remove Salary?' })
		.getByRole('button', { name: 'Remove' })
		.click();
	await expect(page.getByText('No income yet.')).toBeVisible();
});

test('income asks for an account first', async ({ page }, info) => {
	await signInNew(page, info, 'Income no account');
	await page.goto('/income');
	await expect(page.locator('main').getByRole('link', { name: 'Add account' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Add income' })).toHaveCount(0);
});
