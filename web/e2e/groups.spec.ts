import { expect, test } from './fixtures';
import { signIn } from './helpers';
import { closeSeeds, ok, seedGroup, signInOther } from './seed';

test.afterEach(closeSeeds);

type Group = { id: number; members: { id: number; name: string }[] };
type BillType = { name: string; portions: { personId: number; bp: number }[] };
type Recurring = {
	billTypeId: number;
	payee: string;
	payerId: number;
	expectedCents: number;
	dayOfMonth: number;
};

test('create group, add Casey, add Mortgage 50/50, add recurring mortgage', async ({
	page,
	browser
}, info) => {
	// Casey must have signed in once to be offered.
	const casey = await signInOther(browser, 'Casey');
	await signIn(page, 'Jordan', '/groups/new');

	const name = `Home ${info.project.name}`;
	await page.getByLabel('Group name').fill(name);
	await page.getByRole('button', { name: 'Create' }).click();
	await expect(page).toHaveURL(/\/groups\/\d+\/settings$/);
	const groupId = Number(/\/groups\/(\d+)\/settings$/.exec(page.url())![1]);
	await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
	const jordanId = (await ok<{ person: { id: number } }>(await page.request.get('/api/v1/me')))
		.person.id;

	const members = page.getByRole('region', { name: 'Members' });
	await expect(members.getByRole('listitem').filter({ hasText: 'Jordan' })).toBeVisible();
	await members.getByLabel('Person to add').selectOption({ label: 'Casey' });
	await members.getByRole('button', { name: 'Add member' }).click();
	await expect(members.getByRole('listitem').filter({ hasText: 'Casey' })).toBeVisible();

	const types = page.getByRole('region', { name: 'Bill types' });
	await types.getByRole('button', { name: 'Add bill type' }).click();
	await types.getByLabel('Name').fill('Mortgage');
	const split = types.getByRole('group', { name: 'Percentages' });
	await split.getByLabel('Jordan').fill('50');
	await split.getByLabel('Casey').fill('50');
	await expect(split.getByText('Total 100%')).toBeVisible();
	await types.getByRole('button', { name: 'Save bill type' }).click();
	await expect(types.getByRole('listitem').filter({ hasText: 'Mortgage' })).toContainText(
		'Jordan 50%'
	);

	const recurring = page.getByRole('region', { name: 'Recurring bills' });
	await recurring.getByRole('button', { name: 'Add recurring bill' }).click();
	await recurring.getByLabel('Bill type').selectOption({ label: 'Mortgage' });
	await recurring.getByLabel('Payee').fill('Lakeside Lending');
	await recurring.getByLabel('Usual payer').selectOption({ label: 'Jordan' });
	await recurring.getByLabel('Expected amount').fill('1,850');
	await recurring.getByLabel('Day of month').fill('15');
	await expect(recurring.getByText('Months without this day use their last day')).toBeVisible();
	await recurring.getByRole('button', { name: 'Save recurring bill' }).click();
	const row = recurring.getByRole('listitem').filter({ hasText: 'Lakeside Lending' });
	await expect(row).toContainText('Day 15 each month');
	await expect(row).toContainText('$1,850');

	const group = await ok<Group>(await page.request.get(`/api/v1/groups/${groupId}`));
	expect(group.members.map((m) => m.id).sort()).toEqual([jordanId, casey.id].sort());
	const billTypes = await ok<BillType[]>(
		await page.request.get(`/api/v1/groups/${groupId}/bill-types`)
	);
	const mortgage = billTypes.find((t) => t.name === 'Mortgage');
	expect(mortgage?.portions.map((p) => p.bp)).toEqual([5000, 5000]);
	const bills = await ok<Recurring[]>(
		await page.request.get(`/api/v1/groups/${groupId}/recurring-bills`)
	);
	expect(bills).toHaveLength(1);
	expect(bills[0]).toMatchObject({
		payee: 'Lakeside Lending',
		payerId: jordanId,
		expectedCents: 185000,
		dayOfMonth: 15
	});
});

test('new member shows 0% and a prompt to update bill types', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'Newcomer');
	await signInOther(browser, 'Riley');
	// The group menu in the Splits header opens its settings.
	await page.goto(`/splits?group=${s.groupId}`);
	await page.getByRole('button', { name: 'Group menu' }).click();
	await page
		.getByRole('dialog', { name: 'Group menu' })
		.getByRole('link', { name: 'Group settings' })
		.click();
	await expect(page).toHaveURL(new RegExp(`/groups/${s.groupId}/settings$`));

	const members = page.getByRole('region', { name: 'Members' });
	await members.getByLabel('Person to add').selectOption({ label: 'Riley' });
	await members.getByRole('button', { name: 'Add member' }).click();
	await expect(
		members.getByText(
			'Riley was added with 0% in every bill type. Update the bill types so each adds up the way you want.'
		)
	).toBeVisible();
	await expect(members.getByRole('link', { name: 'Update the bill types' })).toHaveAttribute(
		'href',
		'#bill-types'
	);

	const types = page.getByRole('region', { name: 'Bill types' });
	await expect(types.getByRole('listitem').filter({ hasText: 'Household' })).toContainText(
		'Riley 0%'
	);
});

test('remove blocked member shows reason', async ({ page, browser }, info) => {
	// Casey has 50% in the active Household type, so the server refuses.
	const s = await seedGroup(page, browser, info, 'Blocked');
	await page.goto(`/groups/${s.groupId}/settings`);

	const members = page.getByRole('region', { name: 'Members' });
	await members.getByRole('button', { name: 'Remove Casey' }).click();
	const dialog = page.getByRole('dialog', { name: /Remove Casey/ });
	await expect(dialog).toBeVisible();
	await dialog.getByRole('button', { name: 'Remove', exact: true }).click();
	await expect(dialog.getByRole('alert')).toHaveText(
		'Casey has a non-zero portion in an active bill type.'
	);
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	await expect(members.getByRole('listitem').filter({ hasText: 'Casey' })).toBeVisible();
});

test('a person in a group creates another from Profile', async ({ page, browser }, info) => {
	const s = await seedGroup(page, browser, info, 'First');
	await page.goto('/profile');
	const main = page.getByRole('main');
	await expect(main.getByRole('link', { name: s.name })).toBeVisible();
	const create = main.getByRole('link', { name: 'New group' });
	// New group looks like a button, apart from the list of groups.
	await expect(create).toHaveClass(/button/);
	await create.click();
	await expect(page).toHaveURL(/\/groups\/new$/);

	const name = `Second ${info.project.name} ${Date.now()}`;
	await page.getByLabel('Group name').fill(name);
	await page.getByRole('button', { name: 'Create', exact: true }).click();
	await expect(page).toHaveURL(/\/groups\/\d+\/settings$/);

	if (!info.project.name.startsWith('phone')) {
		// With two groups, Splits lists each one under it.
		const nav = page.getByRole('navigation', { name: 'Main' });
		await expect(nav.getByRole('link', { name: 'New group' })).toHaveCount(0);
		await nav.getByRole('button', { name: 'Splits links' }).click();
		await expect(nav.getByRole('link', { name: s.name })).toBeVisible();
		await nav.getByRole('link', { name }).click();
		await expect(page).toHaveURL(/\/splits\?group=\d+/);
		await expect(nav.getByRole('link', { name })).toHaveAttribute('aria-current', 'page');
	}
});
