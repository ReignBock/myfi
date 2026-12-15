import { expect, test } from './fixtures';
import { signInNew } from './helpers';

// Each test signs in as someone new, so the switches start off and no other
// project's test shares them.

test('turning on AI access shows Allow changes', async ({ page }, info) => {
	await signInNew(page, info, 'Riley');
	const section = page.getByRole('region', { name: 'AI access' });
	const access = section.getByRole('switch', { name: 'Allow AI access' });
	await expect(access).not.toBeChecked();
	await expect(section.getByRole('switch', { name: 'Allow changes' })).toHaveCount(0);

	await access.check();
	const changes = section.getByRole('switch', { name: 'Allow changes' });
	await expect(changes).toBeVisible();
	await expect(changes).not.toBeChecked();
	await expect(section.getByRole('link', { name: 'How to connect an AI app' })).toBeVisible();

	await changes.check();
	await expect(changes).toBeChecked();

	// Each change is in Profile's Changes list.
	const list = page.getByRole('region', { name: 'Changes' });
	await expect(list.getByText('turned AI access on')).toBeVisible();
	await expect(list.getByText('allowed changes by the AI')).toBeVisible();

	// Turning access off hides Allow changes and keeps its value.
	await access.uncheck();
	await expect(section.getByRole('switch', { name: 'Allow changes' })).toHaveCount(0);
	await access.check();
	await expect(section.getByRole('switch', { name: 'Allow changes' })).toBeChecked();
});

test('AI access stays off after reload until turned on', async ({ page }, info) => {
	await signInNew(page, info, 'Casey');
	const section = page.getByRole('region', { name: 'AI access' });
	await expect(section.getByRole('switch', { name: 'Allow AI access' })).not.toBeChecked();
	await page.reload();
	const access = page.getByRole('region', { name: 'AI access' }).getByRole('switch', {
		name: 'Allow AI access'
	});
	await expect(access).not.toBeChecked();

	await access.check();
	await expect(access).toBeChecked();
	await page.reload();
	await expect(
		page.getByRole('region', { name: 'AI access' }).getByRole('switch', { name: 'Allow AI access' })
	).toBeChecked();
});
