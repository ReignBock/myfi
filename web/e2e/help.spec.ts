import { expect, test } from './fixtures';
import { signIn } from './helpers';

test('every help link opens a page with a heading, no em-dash, no emoji', async ({ page }) => {
	await signIn(page, 'Jordan', '/help');
	await expect(page.getByRole('heading', { level: 1, name: 'Help' })).toBeVisible();

	const hrefs = await page
		.getByRole('main')
		.getByRole('link')
		.evaluateAll((links) => links.map((a) => a.getAttribute('href') ?? ''));
	expect(hrefs.length).toBe(6);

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
