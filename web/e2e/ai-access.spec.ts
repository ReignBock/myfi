import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { changeLine } from './history';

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
	const lines = changeLine(list, 'Changed AI access');
	await expect(lines).toHaveCount(2);
	await expect(lines.first()).toContainText('Allow changes from Off to On');
	await expect(lines.last()).toContainText('Allow AI access from Off to On');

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

test('a failed save puts the switches back', async ({ page }, info) => {
	await signInNew(page, info, 'Jordan');
	const section = page.getByRole('region', { name: 'AI access' });
	const access = section.getByRole('switch', { name: 'Allow AI access' });
	await expect(access).not.toBeChecked();

	await page.route('**/api/v1/profile/ai-access', (route) =>
		route.request().method() === 'PUT'
			? route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{}' })
			: route.continue()
	);
	await access.check({ force: true }).catch(() => {});
	await expect(section.getByRole('alert')).toBeVisible();
	await expect(access).not.toBeChecked();
	await expect(section.getByRole('switch', { name: 'Allow changes' })).toHaveCount(0);

	// With access on, a failed Allow changes save also puts it back.
	await page.unroute('**/api/v1/profile/ai-access');
	await access.check();
	const changes = section.getByRole('switch', { name: 'Allow changes' });
	// The switches stay disabled until the save finishes; a forced click on a
	// disabled switch sends nothing.
	await expect(changes).toBeEnabled();
	await page.route('**/api/v1/profile/ai-access', (route) =>
		route.request().method() === 'PUT'
			? route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{}' })
			: route.continue()
	);
	await changes.check({ force: true }).catch(() => {});
	await expect(section.getByRole('alert')).toBeVisible();
	await expect(changes).not.toBeChecked();
});
