import { expect, test } from './fixtures';
import { signIn } from './helpers';

test('every help link opens a page with a heading, no em-dash, no emoji', async ({ page }) => {
	await signIn(page, 'Jordan', '/help');
	await expect(page.getByRole('heading', { level: 1, name: 'Help' })).toBeVisible();

	const hrefs = await page
		.getByRole('main')
		.getByRole('link')
		.evaluateAll((links) => links.map((a) => a.getAttribute('href') ?? ''));
	expect(hrefs.length).toBe(17);

	const pages = ['/help', ...hrefs];
	for (const href of pages) {
		await page.goto(href);
		await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1);
		await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
		if (href !== '/help') {
			await expect(
				page.getByRole('main').getByRole('link', { name: 'Back to Help' })
			).toBeVisible();
		}
		const text = await page.evaluate(() => document.body.innerText);
		expect(text, href).not.toContain('—');
		expect(text, href).not.toMatch(/\p{Extended_Pictographic}/u);
	}
});

test('each bank sync help page opens from the help index with its title', async ({ page }) => {
	const topics = [
		'Connect your bank',
		'Manual accounts and predictions',
		'Finance days',
		'Link transactions and auto-confirm',
		'Share an account',
		'Savings',
		'Connect an AI app'
	];
	await signIn(page, 'Jordan', '/help');
	for (const title of topics) {
		await page.getByRole('main').getByRole('link', { name: title, exact: true }).click();
		await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();
		await expect(page).toHaveTitle(`${title} - Help - myFi`);
		await page.getByRole('main').getByRole('link', { name: 'Back to Help' }).click();
		await expect(page.getByRole('heading', { level: 1, name: 'Help' })).toBeVisible();
	}
});

test('the finance day help page opens from the help index', async ({ page }) => {
	await signIn(page, 'Jordan', '/help');
	await page.getByRole('main').getByRole('link', { name: 'The finance day', exact: true }).click();
	await expect(page.getByRole('heading', { level: 1, name: 'The finance day' })).toBeVisible();
	await expect(page).toHaveTitle('The finance day - Help - myFi');
	await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveText([
		'Open the finance day',
		'Budget panels',
		'Set up a panel',
		'Work through the steps',
		'Expected transactions',
		'Paid from',
		'The look-ahead'
	]);
});
