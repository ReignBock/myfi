import { expect, test } from './fixtures';

test('a deep link loads the app', async ({ page }) => {
	await page.goto('/no-access');
	await expect(page).toHaveTitle('myFi');
});
