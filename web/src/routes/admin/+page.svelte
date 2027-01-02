<script lang="ts">
	import TagTip from '#lib/components/TagTip.svelte';
	import { onMount } from 'svelte';
	import { api, ApiError, call, isSignedOut } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Field from '#lib/components/Field.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import RowMenu from '#lib/components/RowMenu.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadMe } from '#lib/session.ts';
	import { formatDateTime } from '#lib/dates.svelte.ts';

	type Person = components['schemas']['AdminPerson'];

	let people = $state<Person[] | null>(null);
	// The last failure the page shows in place of the list, or null.
	let failure = $state<{ text: string; error: unknown } | null>(null);

	// The person an open dialog is about.
	let target = $state<Person | null>(null);
	let newSub = $state('');
	let subError = $state('');
	let relinkDialog = $state<ConfirmDialog>();
	let removeDialog = $state<ConfirmDialog>();
	let restoreDialog = $state<ConfirmDialog>();

	async function load() {
		failure = null;
		try {
			// /me sets the time zone and date format the times show in.
			await loadMe();
			people = await call<Person[]>(api.GET('/admin/people'));
		} catch (err) {
			people = null;
			failure = { text: 'The people could not be loaded.', error: err };
		}
	}

	onMount(load);

	function lastSignIn(p: Person): string {
		return p.lastSignInAt ? formatDateTime(p.lastSignInAt) : 'Never';
	}

	function groupNames(p: Person): string {
		return p.groups.length > 0 ? p.groups.join(', ') : 'None';
	}

	function open(dialog: ConfirmDialog | undefined, p: Person, from: HTMLElement) {
		target = p;
		newSub = '';
		subError = '';
		dialog?.show(from);
	}

	// A person's row menu: Relink, then Remove access or Restore access.
	const actions = (p: Person) => [
		{
			label: 'Relink',
			needsConnection: true,
			onclick: (from: HTMLElement) => open(relinkDialog, p, from)
		},
		p.accessRemoved
			? {
					label: 'Restore access',
					needsConnection: true,
					onclick: (from: HTMLElement) => open(restoreDialog, p, from)
				}
			: {
					label: 'Remove access',
					needsConnection: true,
					onclick: (from: HTMLElement) => open(removeDialog, p, from)
				}
	];

	/** Runs an action on the target, reloads the list, and returns a message on failure. */
	async function act(
		run: (id: number) => Promise<{ data?: unknown; error?: unknown; response: Response }>
	) {
		if (!target) return;
		try {
			await call(run(target.id));
		} catch (err) {
			// A 401 has already sent the browser to sign in, unless it did so in
			// the last 30 seconds. The page then offers Sign in again.
			if (isSignedOut(err)) {
				failure = { text: 'The change could not be saved.', error: err };
				return;
			}
			if (err instanceof ApiError) return err.problem.detail ?? err.problem.title;
			return 'The change could not be saved. Try again.';
		}
		await load();
	}

	function checkSub(): boolean {
		subError = newSub.trim() ? '' : 'Enter the new sign-in ID.';
		return !subError;
	}

	async function relink(): Promise<string | void> {
		const sub = newSub.trim();
		return act((personId) =>
			api.POST('/admin/people/{personId}/relink', {
				params: { path: { personId } },
				body: { sub }
			})
		);
	}

	const remove = () =>
		act((personId) =>
			api.POST('/admin/people/{personId}/remove-access', { params: { path: { personId } } })
		);
	const restore = () =>
		act((personId) =>
			api.POST('/admin/people/{personId}/restore-access', { params: { path: { personId } } })
		);
</script>

<Page title="People">
	{#if failure}
		<LoadFailed text={failure.text} error={failure.error} onretry={load} />
	{:else if !people}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="row" /><Skeleton class="row" /><Skeleton class="row" />
		</div>
	{:else if people.length === 0}
		<p>Nobody has signed in yet.</p>
	{:else}
		<table class="data">
			<thead>
				<tr>
					<th scope="col">Person</th>
					<th scope="col">Last sign-in</th>
					<th scope="col">Groups</th>
					<th scope="col" class="act"><span class="visually-hidden">Actions</span></th>
				</tr>
			</thead>
			<tbody>
				{#each people as p (p.id)}
					<tr>
						<th scope="row" class="desc">
							{p.name}{#if p.accessRemoved}<TagTip tag="Access removed">
									<span class="tag">Access removed</span>
								</TagTip>{/if}
							<span class="note id">{p.sub}</span>
						</th>
						<td class="date">{lastSignIn(p)}</td>
						<td>{groupNames(p)}</td>
						<td class="act"><RowMenu label="Actions for {p.name}" items={actions(p)} /></td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
</Page>

<ConfirmDialog
	bind:this={relinkDialog}
	title={`Relink ${target?.name ?? ''}?`}
	confirmLabel="Relink"
	busyLabel="Relinking"
	validate={checkSub}
	about={target?.name}
	onconfirm={relink}
>
	{#snippet body()}
		<p>The person signs in again with the new ID. Their data stays.</p>
		<Field label="New sign-in ID" error={subError}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					required
					aria-describedby={describedby}
					aria-invalid={invalid}
					bind:value={newSub}
				/>
			{/snippet}
		</Field>
	{/snippet}
</ConfirmDialog>

<ConfirmDialog
	bind:this={removeDialog}
	title={`Remove access for ${target?.name ?? ''}?`}
	confirmLabel="Remove access"
	busyLabel="Removing"
	about={target?.name}
	onconfirm={remove}
>
	{#snippet body()}
		<p>They are signed out and cannot sign in. Their bills and history stay.</p>
	{/snippet}
</ConfirmDialog>

<ConfirmDialog
	bind:this={restoreDialog}
	title={`Restore access for ${target?.name ?? ''}?`}
	confirmLabel="Restore access"
	busyLabel="Restoring"
	about={target?.name}
	onconfirm={restore}
>
	{#snippet body()}
		<p>They can sign in again.</p>
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	th[scope='row'] {
		color: var(--text);
		font-size: var(--text-sm);
		font-weight: 500;
		overflow-wrap: anywhere;
	}
	/* The day goes above the time, so the row's menu stays on the screen. */
	@media (max-width: 1023px) {
		table.data .date {
			white-space: normal;
		}
	}
	.id {
		display: block;
		margin: var(--space-1) 0 0;
		overflow-wrap: anywhere;
		color: var(--muted);
		font-family: ui-monospace, monospace;
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.tag {
		margin-left: var(--space-2);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.row) {
		height: 72px;
	}
</style>
