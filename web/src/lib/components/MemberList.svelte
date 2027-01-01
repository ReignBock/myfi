<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { maxMembers } from '#lib/groupSettings.ts';
	import Avatar from './Avatar.svelte';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Field from './Field.svelte';
	import Skeleton from './Skeleton.svelte';

	type Group = components['schemas']['Group'];
	type Person = components['schemas']['Person'];

	// The group's members: add someone from the people who have signed in, and
	// remove a member after a confirm. The server decides who may leave; its
	// reason shows in the dialog. onchange gets the group the server returns.
	let {
		group,
		meId,
		onchange,
		onleft
	}: {
		group: Group;
		meId: number | undefined;
		onchange: (g: Group) => void;
		/** Runs with the group's ID after the signed-in person removed themselves. */
		onleft: (groupId: number) => void;
	} = $props();

	const uid = $props.id();

	let people = $state<Person[] | null>(null);
	let peopleFailed = $state(false);
	let pick = $state<number | null>(null);
	let adding = $state(false);
	let addError = $state('');
	let added = $state<string | null>(null);
	const late = lateAnswers();

	$effect(() => {
		untrack(() => void loadPeople());
	});

	async function loadPeople() {
		peopleFailed = false;
		try {
			people = await call(api.GET('/people'));
		} catch {
			peopleFailed = true;
		}
	}

	const full = $derived(group.members.length >= maxMembers);
	const candidates = $derived(
		(people ?? []).filter((p) => !group.members.some((m) => m.id === p.id))
	);

	// Keep the choice on someone who can still be added.
	$effect(() => {
		if (!candidates.some((p) => p.id === pick)) pick = candidates[0]?.id ?? null;
	});

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (adding || pick == null || full) return;
		adding = true;
		addError = '';
		added = null;
		const person = candidates.find((p) => p.id === pick);
		try {
			const g = await call(
				api.POST('/groups/{groupId}/members', {
					params: { path: { groupId: group.id } },
					body: { personId: pick }
				})
			);
			added = person?.name ?? 'The new member';
			onchange(g);
		} catch (err) {
			const text =
				err instanceof ApiError && (err.status === 422 || err.status === 409)
					? (err.problem.detail ?? err.problem.title)
					: 'The member could not be added. Try again.';
			if (!late.said(text, person?.name)) addError = text;
		} finally {
			adding = false;
		}
	}

	// Remove asks first, in a dialog.
	let removeDialog = $state<ConfirmDialog>();
	let target = $state<Person | null>(null);

	function askRemove(e: MouseEvent, p: Person) {
		target = p;
		void removeDialog?.show(e.currentTarget as HTMLElement);
	}

	async function confirmRemove(): Promise<string | void> {
		if (!target) return;
		const p = target;
		const groupId = group.id;
		try {
			const g = await call(
				api.DELETE('/groups/{groupId}/members/{personId}', {
					params: { path: { groupId, personId: p.id } }
				})
			);
			added = null;
			if (p.id === meId) {
				onleft(groupId);
				return;
			}
			onchange(g);
		} catch (err) {
			return err instanceof ApiError && err.status === 409
				? (err.problem.detail ?? err.problem.title)
				: 'The member could not be removed. Try again.';
		}
	}
</script>

<section aria-labelledby="{uid}-title">
	<h2 id="{uid}-title">Members</h2>
	<ul class="members">
		{#each group.members as m (m.id)}
			<li>
				<Avatar name={m.name} picture={m.pictureUrl} />
				<span class="name">{m.name}{m.id === meId ? ' (you)' : ''}</span>
				<Button variant="secondary" needsConnection onclick={(e) => askRemove(e, m)}>
					<span aria-hidden="true">Remove</span>
					<span class="visually-hidden">Remove {m.name}</span>
				</Button>
			</li>
		{/each}
	</ul>

	{#if added}
		<p class="notice" role="status">
			{added} was added with 0% in every bill type.
			<a href="#bill-types">Update the bill types</a> so each adds up the way you want.
		</p>
	{/if}

	{#if full}
		<p class="muted">A group can have up to 4 people.</p>
	{:else if peopleFailed}
		<p class="error" role="alert">The people who can be added could not be loaded.</p>
		<div><Button variant="secondary" onclick={loadPeople}>Try again</Button></div>
	{:else if people === null}
		<div role="status" aria-label="Loading">
			<Skeleton class="sk-field" />
		</div>
	{:else if candidates.length === 0}
		<p class="muted">Nobody else can be added yet. People appear here after they sign in once.</p>
	{:else}
		<form class="add" novalidate onsubmit={add} aria-busy={adding}>
			<Field label="Person to add" error={addError}>
				{#snippet input({ id, describedby, invalid })}
					<select {id} bind:value={pick} aria-describedby={describedby} aria-invalid={invalid}>
						{#each candidates as p (p.id)}
							<option value={p.id}>{p.name}</option>
						{/each}
					</select>
				{/snippet}
			</Field>
			<Button type="submit" needsConnection disabled={adding}>
				{adding ? 'Adding' : 'Add member'}
			</Button>
		</form>
	{/if}
</section>

<ConfirmDialog
	bind:this={removeDialog}
	title={target
		? `${target.id === meId ? 'Leave' : `Remove ${target.name} from`} ${group.name}?`
		: ''}
	confirmLabel="Remove"
	busyLabel="Removing"
	about={target?.name}
	onconfirm={confirmRemove}
	onclose={() => (target = null)}
>
	{#snippet body()}
		<p>
			{target?.id === meId
				? 'You will no longer see this group or its bills.'
				: `${target?.name} will no longer see this group or its bills. Bills already entered keep their split.`}
		</p>
	{/snippet}
</ConfirmDialog>

<style>
	section {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	.members {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.members li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.name {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.muted {
		color: var(--muted);
	}
	.notice {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.error {
		color: var(--attention);
	}
	.add {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.add :global(.field) {
		flex: 1;
		min-width: 0;
	}
	section :global(.sk-field) {
		height: 64px;
	}
	@media (min-width: 768px) {
		.add {
			flex-direction: row;
			align-items: flex-end;
		}
	}
</style>
