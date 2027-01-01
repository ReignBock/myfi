import { expect, test } from './fixtures';
import { signIn } from './helpers';

test('every help link opens a page with a heading, no em-dash, no emoji', async ({ page }) => {
	await signIn(page, 'Jordan', '/help');
	await expect(page.getByRole('heading', { level: 1, name: 'Help' })).toBeVisible();

	const links = await page
		.getByRole('main')
		.getByRole('link')
		.evaluateAll((all) =>
			all.map((a) => ({ href: a.getAttribute('href') ?? '', name: a.textContent?.trim() ?? '' }))
		);
	expect(links.length).toBe(17);

	for (const { href, name } of [{ href: '/help', name: 'Help' }, ...links]) {
		await page.goto(href);
		await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1);
		await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
		await expect(page).toHaveTitle(href === '/help' ? 'Help - myFi' : `${name} - Help - myFi`);
		if (href !== '/help') {
			await expect(
				page.getByRole('main').getByRole('link', { name: 'Back to Help' })
			).toBeVisible();
			// The prose sits on the page's surface, no wider than 80 characters.
			const prose = page.locator('main .surface .prose');
			await expect(prose).toHaveCount(1);
			const fits = await prose.evaluate((el) => {
				const probe = document.createElement('span');
				probe.textContent = '0'.repeat(80);
				probe.setAttribute('aria-hidden', 'true');
				el.appendChild(probe);
				const limit = probe.getBoundingClientRect().width;
				probe.remove();
				return el.getBoundingClientRect().width <= limit + 1;
			});
			expect(fits, href).toBe(true);
		}
		const text = await page.evaluate(() => document.body.innerText);
		expect(text, href).not.toContain('—');
		expect(text, href).not.toMatch(/\p{Extended_Pictographic}/u);
	}
});
