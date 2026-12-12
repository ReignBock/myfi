<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { goto, invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import BillTypeEditor from '#lib/components/BillTypeEditor.svelte';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import Field from '#lib/components/Field.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import MemberList from '#lib/components/MemberList.svelte';
	import RecurringEditor from '#lib/components/RecurringEditor.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { maxName, nameError } from '#lib/groupSettings.ts';
	import { loadMe, type Me } from '#lib/session.ts';

	type BillType = components['schemas']['BillType'];
	type Group = components['schemas']['Group'];

	const groupId = $derived(Number(page.params.id));

	let group = $state<Group | null>(null);
	let me = $state<Me | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'missing'>('loading');
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);
	let types = $state<BillType[] | null>(null);

	let seq = 0;

	$effect(() => {
		const id = groupId;
		untrack(() => void load(id));
	});

	async function load(id: number) {
		const s = ++seq;
		status = 'loading';
		group = null;
		types = null;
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

	async function rename(e: SubmitEvent) {
		e.preventDefault();
		if (renaming || !group) return;
		renamed = false;
		nameErr = nameError(name) ?? '';
		if (!nameErr) {
			renaming = true;
			try {
				group = await call(
					api.PATCH('/groups/{groupId}', {
						params: { path: { groupId: group.id } },
						body: { name: name.trim() }
					})
				);
				name = group.name;
				renamed = true;
				// The sidebar and Splits show the new name.
				await invalidateAll();
			} catch (err) {
				nameErr =
					err instanceof ApiError && err.status === 422
						? (err.problem.detail ?? err.problem.title)
						: 'The name could not be saved. Try again.';
			} finally {
				renaming = false;
			}
		}
		if (nameErr) {
			await tick();
			nameForm?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
		}
	}

	async function left() {
		await invalidateAll();
		await goto(resolve('/(app)/splits'));
	}
</script>

{#if status === 'loading'}
	<h1>Group settings</h1>
	<div class="sections" role="status" aria-label="Loading">
		{#each [1, 2, 3] as n (n)}
			<Card><Skeleton class="sk-card" /></Card>
		{/each}
	</div>
{:else if status === 'failed'}
	<h1>Group settings</h1>
	<Card>
		<LoadFailed
			text="This group could not be loaded."
			error={failure}
			onretry={() => load(groupId)}
		/>
	</Card>
{:else if status === 'missing' || !group}
	<h1>Group settings</h1>
	<Card>
		<p class="lead">This group could not be found, or you are not a member.</p>
		<a href={resolve('/(app)/splits')}>Go to Splits</a>
	</Card>
{:else}
	<header class="head">
		<h1>{group.name}</h1>
		<a href={resolve(`/(app)/splits?group=${group.id}`)}>Go to Splits</a>
	</header>
	<div class="sections">
		<Card>
			<section aria-labelledby="name-title">
				<h2 id="name-title">Name</h2>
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
			</section>
		</Card>

		<Card>
			<MemberList {group} meId={me?.person?.id} onchange={(g) => (group = g)} onleft={left} />
		</Card>

		<Card>
			<BillTypeEditor groupId={group.id} members={group.members} bind:types />
		</Card>

		<Card>
			<RecurringEditor
				groupId={group.id}
				members={group.members}
				{types}
				currentMonth={group.currentMonth}
				today={me?.today ?? `${group.currentMonth}-01`}
				meId={me?.person?.id}
			/>
		</Card>
	</div>
{/if}

<style>
	h1 {
		margin-bottom: var(--space-3);
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-2);
	}
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	.sections {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	section,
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
	.sections :global(.sk-card) {
		height: 120px;
	}
	@media (min-width: 768px) {
		.sections {
			max-width: 640px;
		}
	}
</style>
