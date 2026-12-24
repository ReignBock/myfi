import { simplefinURL } from './constants';
import { expect, test } from './fixtures';
import { signInNew } from './helpers';
import { changeLine } from './history';

// A connection and finance days belong to one person, and Sync now has a
// 15 minute limit per connection. So each test signs in as someone new,
// named for the test and the project, and never shares a person with the
// other three projects.

test('connect a bank and sync now', async ({ page, request }, info) => {
	await signInNew(page, info, 'Bank');
	const bank = page.getByRole('region', { name: 'Bank connection' });
	const field = bank.getByLabel('Setup token');
	await expect(field).toHaveAttribute('type', 'password');

	// A token that is not one is refused, and the field is cleared.
	await field.fill('not a setup token');
	await bank.getByRole('button', { name: 'Connect' }).click();
	await expect(bank.getByText('This is not a SimpleFIN setup token.')).toBeVisible();
	await expect(field).toHaveValue('');

	const token = await (await request.get(`${simplefinURL}/setup-token`)).text();
	await field.fill(token);
	await bank.getByRole('button', { name: 'Connect' }).click();
	await expect(bank.getByText('Connected', { exact: true })).toBeVisible();

	// The token is gone from the page and from the device.
	await expect(page.getByLabel('Setup token')).toHaveCount(0);
	expect(await page.content()).not.toContain(token);
	const stored = await page.evaluate(() =>
		JSON.stringify([{ ...localStorage }, { ...sessionStorage }])
	);
	expect(stored).not.toContain(token);

	// Connect runs the first sync itself, so Sync now is already used.
	const syncNow = bank.getByRole('button', { name: /^Sync now/ });
	await expect(bank.getByText(/^Synced\. \d+ new transactions?, \d+ updated\.$/)).toBeVisible();
	await expect(bank.getByText(/^Available again at .+, \d{1,2}:\d{2}\s[AP]M\.$/)).toBeVisible();
	await expect(syncNow).toBeDisabled();
	await expect(bank.getByText(/^Last synced .+\.$/)).toBeVisible();

	// After a reload the limit still shows.
	await page.reload();
	await expect(bank.getByRole('button', { name: /^Sync now/ })).toBeDisabled();
	await expect(bank.getByText(/^Available again at /)).toBeVisible();

	// Disconnecting keeps the accounts and offers to connect again.
	await bank.getByRole('button', { name: 'Disconnect' }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Disconnect' }).click();
	await expect(bank.getByText('Disconnected', { exact: true })).toBeVisible();
	await expect(bank.getByLabel('Setup token')).toBeVisible();
});

test('finance days save', async ({ page }, info) => {
	await signInNew(page, info, 'Finance days');
	const days = page.getByRole('region', { name: 'Finance days' });
	await expect(days.getByText('You have no finance days yet.')).toBeVisible();

	await days.getByRole('button', { name: 'Add a finance day' }).click();
	await days.getByRole('button', { name: 'Add a finance day' }).click();
	await expect(days.getByLabel('Finance day 1')).toHaveValue('1');
	await days.getByLabel('Finance day 2').selectOption('1');
	await days.getByRole('button', { name: 'Save finance days' }).click();
	await expect(days.getByText('Each finance day can be chosen only once.')).toBeVisible();

	await days.getByLabel('Finance day 2').selectOption('15');
	await days.getByRole('button', { name: 'Save finance days' }).click();
	await expect(days.getByText('Finance days saved.')).toBeVisible();

	await page.reload();
	const reloaded = page.getByRole('region', { name: 'Finance days' });
	await expect(reloaded.getByLabel('Finance day 1')).toHaveValue('1');
	await expect(reloaded.getByLabel('Finance day 2')).toHaveValue('15');
	await expect(reloaded.getByLabel('Finance day 3')).toHaveCount(0);
});

test('saving finance days shows in Profile changes', async ({ page }, info) => {
	await signInNew(page, info, 'Finance changes');
	const changes = page.getByRole('region', { name: 'Changes' });
	await expect(changes.getByText('No changes yet.')).toBeVisible();

	const days = page.getByRole('region', { name: 'Finance days' });
	await days.getByRole('button', { name: 'Add a finance day' }).click();
	await days.getByRole('button', { name: 'Add a finance day' }).click();
	await days.getByLabel('Finance day 2').selectOption('15');
	await days.getByRole('button', { name: 'Save finance days' }).click();
	await expect(days.getByText('Finance days saved.')).toBeVisible();

	// The list loads again after the save, and again after a reload.
	await expect(changeLine(changes, 'Changed Finance days')).toContainText('1, 15');
	await page.reload();
	await expect(changeLine(changes, 'Changed Finance days')).toContainText('1, 15');
	await expect(changes.getByRole('button', { name: 'AI', exact: true })).toHaveCount(0);
});
