<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import { tick, untrack } from 'svelte';
	import { goto, invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import BillTypeEditor from '#lib/components/BillTypeEditor.svelte';
	import Button from '#lib/components/Button.svelte';
	import Field from '#lib/components/Field.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import MemberList from '#lib/components/MemberList.svelte';
	import Page from '#lib/components/Page.svelte';
	import Section from '#lib/components/Section.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { maxName, nameError } from '#lib/groupSettings.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { onScreen } from '#lib/onScreen.ts';
	import { loadMe, type Me } from '#lib/session.ts';

	type Group = components['schemas']['Group'];

	const groupId = $derived(Number(page.params.id));

	let group = $state<Group | null>(null);
	let me = $state<Me | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'missing'>('loading');
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);

	let seq = 0;

	$effect(() => {
		const id = groupId;
		untrack(() => void load(id));
	});

	async function load(id: number) {
		const s = ++seq;
		status = 'loading';
		group = null;
		if (!Number.isInteger(id) || id < 1) {
			status = 'missing';
			return;
		}
		try {
			const [m, g] = await Promise.all([
				loadMe(),
				call(api.GET('/groups/{groupId}', { params: { path: { groupId: id } } }))
			]);
			if (s !== seq) return;
			me = m;
			group = g;
			name = g.name;
			status = 'ready';
		} catch (e) {
			if (s !== seq) return;
			failure = e;
			status =
				e instanceof ApiError && (e.status === 403 || e.status === 404) ? 'missing' : 'failed';
		}
	}

	// The name section.
	let name = $state('');
	let nameErr = $state('');
	let renaming = $state(false);
	let renamed = $state(false);
	let nameForm = $state<HTMLElement>();
	const late = lateAnswers();

	async function rename(e: SubmitEvent) {
		e.preventDefault();
		if (renaming || !group) return;
		renamed = false;
		nameErr = nameError(name) ?? '';
		if (!nameErr) {
			renaming = true;
			const [s, was] = [seq, group.name];
			try {
				const saved = await call(
					api.PATCH('/groups/{groupId}', {
						params: { path: { groupId: group.id } },
						body: { name: name.trim() }
					})
				);
				// The next group's settings keep their own name.
				if (s === seq) {
					group = saved;
					name = saved.name;
					renamed = true;
				}
				// The sidebar and Splits show the new name.
				await invalidateAll();
			} catch (err) {
				const text =
					err instanceof ApiError && err.status === 422
						? (err.problem.detail ?? err.problem.title)
						: 'The name could not be saved. Try again.';
				if (!late.said(text, was, s === seq)) nameErr = text;
			} finally {
				renaming = false;
			}
		}
		if (nameErr) {
			await tick();
			nameForm?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
		}
	}

	const here = onScreen();

	/** After the person left the group with this ID: on to Splits, unless they went elsewhere. */
	async function left(id: number) {
		await invalidateAll();
		if (here() && id === groupId) await goto(resolve('/(app)/splits'));
	}
</script>

<Page
	title={status === 'ready' && group ? group.name : 'Group settings'}
	actions={status === 'ready' && group ? toSplits : undefined}
>
	{#if status === 'loading'}
		<div class="parts" role="status" aria-label="Loading">
			{#each [1, 2, 3] as n (n)}
				<Skeleton class="sk-part" />
			{/each}
		</div>
	{:else if status === 'failed'}
		<LoadFailed
			text="This group could not be loaded."
			error={failure}
			onretry={() => load(groupId)}
		/>
	{:else if status === 'missing' || !group}
		<p class="lead">This group could not be found, or you are not a member.</p>
		<p><ButtonLink variant="secondary" href={resolve('/(app)/splits')}>Go to Splits</ButtonLink></p>
	{:else}
		<div class="parts">
			<Section title="Name" id="name-title">
				<form novalidate onsubmit={rename} aria-busy={renaming} bind:this={nameForm}>
					<Field label="Group name" error={nameErr}>
						{#snippet input({ id, describedby, invalid })}
							<input
								{id}
								type="text"
								autocomplete="off"
								maxlength={maxName}
								bind:value={name}
								oninput={() => (renamed = false)}
								aria-describedby={describedby}
								aria-invalid={invalid}
							/>
						{/snippet}
					</Field>
					<div class="actions">
						{#if renamed}
							<p class="saved" role="status">Name saved.</p>
						{/if}
						<Button type="submit" needsConnection disabled={renaming}>
							{renaming ? 'Saving' : 'Save name'}
						</Button>
					</div>
				</form>
			</Section>

			<div class="part">
				<MemberList
					{group}
					meId={me?.person?.id}
					onchange={(g) => {
						if (g.id === group?.id) group = g;
					}}
					onleft={left}
				/>
			</div>

			<div class="part">
				<BillTypeEditor groupId={group.id} members={group.members} />
			</div>
		</div>
	{/if}
</Page>

{#snippet toSplits()}
	{#if group}
		<ButtonLink variant="secondary" href={resolve(`/(app)/splits?group=${group.id}`)}>
			Go to Splits
		</ButtonLink>
	{/if}
{/snippet}

<style>
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.actions {
		display: flex;
		justify-content: flex-end;
		align-items: center;
		gap: var(--space-3);
	}
	.saved {
		color: var(--muted);
	}
	/* The member and bill type editors bring their own section and
	   heading; each sits like a Section, after a divider. */
	.part {
		padding: var(--space-4) 0;
		border-top: 1px solid var(--border);
	}
	.parts {
		display: flex;
		flex-direction: column;
	}
	.parts[role='status'] {
		gap: var(--space-3);
	}
	.parts :global(.sk-part) {
		height: 120px;
	}
	@media (min-width: 768px) {
		.parts {
			max-width: 640px;
		}
	}
</style>
