<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError, call, isSignedOut } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Field from '#lib/components/Field.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { formatDayTime } from '#lib/historyText.ts';
	import { loadMe } from '#lib/session.ts';

	type Person = components['schemas']['AdminPerson'];

	let people = $state<Person[] | null>(null);
	// The last failure the page shows in place of the list, or null.
	let failure = $state<{ text: string; error: unknown } | null>(null);
	let timeZone = $state('UTC');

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
			const me = await loadMe();
			timeZone = me.timeZone;
			people = await call<Person[]>(api.GET('/admin/people'));
		} catch (err) {
			people = null;
			failure = { text: 'The people could not be loaded.', error: err };
		}
	}

	onMount(load);

	function lastSignIn(p: Person): string {
		return p.lastSignInAt ? formatDayTime(p.lastSignInAt, timeZone) : 'Never';
	}

	function groupNames(p: Person): string {
		return p.groups.length > 0 ? p.groups.join(', ') : 'None';
	}

	function open(dialog: ConfirmDialog | undefined, p: Person, e: MouseEvent) {
		target = p;
		newSub = '';
		subError = '';
		dialog?.show(e.currentTarget as HTMLElement);
	}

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

{#snippet actions(p: Person)}
	<div class="actions">
		<Button variant="secondary" needsConnection onclick={(e) => open(relinkDialog, p, e)}>
			Relink {p.name}
		</Button>
		{#if p.accessRemoved}
			<Button variant="secondary" needsConnection onclick={(e) => open(restoreDialog, p, e)}>
				Restore access for {p.name}
			</Button>
		{:else}
			<Button variant="secondary" needsConnection onclick={(e) => open(removeDialog, p, e)}>
				Remove access for {p.name}
			</Button>
		{/if}
	</div>
{/snippet}

<h2>People</h2>
{#if failure}
	<LoadFailed text={failure.text} error={failure.error} onretry={load} />
{:else if !people}
	<div class="stack" role="status" aria-label="Loading">
		<Skeleton class="row" /><Skeleton class="row" /><Skeleton class="row" />
	</div>
{:else if people.length === 0}
	<p>Nobody has signed in yet.</p>
{:else}
	<table>
		<thead>
			<tr>
				<th scope="col">Name</th>
				<th scope="col">Sign-in ID</th>
				<th scope="col">Last sign-in</th>
				<th scope="col">Groups</th>
				<th scope="col">Actions</th>
			</tr>
		</thead>
		<tbody>
			{#each people as p (p.id)}
				<tr>
					<th scope="row">
						{p.name}
						{#if p.accessRemoved}<span class="badge">Access removed</span>{/if}
					</th>
					<td class="id">{p.sub}</td>
					<td>{lastSignIn(p)}</td>
					<td>{groupNames(p)}</td>
					<td>{@render actions(p)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
	<ul class="cards">
		{#each people as p (p.id)}
			<li>
				<Card>
					<p class="name">
						{p.name}
						{#if p.accessRemoved}<span class="badge">Access removed</span>{/if}
					</p>
					<p class="meta">Sign-in ID: <span class="id">{p.sub}</span></p>
					<p class="meta">Last sign-in: {lastSignIn(p)}</p>
					<p class="meta">Groups: {groupNames(p)}</p>
					{@render actions(p)}
				</Card>
			</li>
		{/each}
	</ul>
{/if}

<ConfirmDialog
	bind:this={relinkDialog}
	title={`Relink ${target?.name ?? ''}?`}
	confirmLabel="Relink"
	busyLabel="Relinking"
	validate={checkSub}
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
	onconfirm={restore}
>
	{#snippet body()}
		<p>They can sign in again.</p>
	{/snippet}
</ConfirmDialog>

<style>
	h2 {
		margin: 0 0 var(--space-3);
		font-size: var(--text-lg);
	}
	p {
		margin: 0;
	}
	table {
		display: none;
		width: 100%;
		border-collapse: collapse;
		font-size: var(--text-sm);
	}
	th,
	td {
		padding: var(--space-2);
		border-bottom: 1px solid var(--border);
		text-align: left;
		vertical-align: top;
	}
	thead th {
		color: var(--muted);
		font-weight: 400;
	}
	.cards {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	@media (min-width: 768px) {
		table {
			display: table;
		}
		.cards {
			display: none;
		}
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.row) {
		height: 72px;
	}
	.name {
		font-weight: 600;
	}
	.meta {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.id {
		overflow-wrap: anywhere;
		font-family: ui-monospace, monospace;
		font-size: var(--text-xs);
	}
	.badge {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
</style>
