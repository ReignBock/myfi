import { expect, test } from './fixtures';

// The fixture's own check: a CSP violation fails the test. test.fail marks
// these as expected to fail, so the run stays green only while the fixture
// catches them.
test.fail('an inline style blocked by the CSP fails the test', async ({ page }) => {
	await page.goto('/');
	await expect(page).toHaveTitle('myFi');
	await page.evaluate(() => {
		document.body.insertAdjacentHTML('beforeend', '<p style="color: red">x</p>');
	});
});

test.fail('an uncaught exception fails the test', async ({ page }) => {
	await page.goto('/');
	await expect(page).toHaveTitle('myFi');
	await page.evaluate(() => {
		setTimeout(() => {
			throw new Error('boom');
		}, 0);
	});
	await page.waitForTimeout(100);
});
