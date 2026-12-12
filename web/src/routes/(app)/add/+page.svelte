<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		activeTypes,
		defaults,
		problemErrors,
		toInput,
		validate,
		type FormState
	} from '#lib/billForm.ts';
	import BillForm from '#lib/components/BillForm.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Card from '#lib/components/Card.svelte';
	import Field from '#lib/components/Field.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadMe } from '#lib/session.ts';

	type Group = components['schemas']['Group'];
	type BillType = components['schemas']['BillType'];

	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	// The group comes from ?group=. Without one, or with one the person cannot
	// open, the form starts on the first group and offers a group select when
	// there is more than one.
	const groupParam = $derived(page.url.searchParams.get('group'));
	const named = $derived(data.groups.find((g) => String(g.id) === groupParam));
	const pickable = $derived(!named && data.groups.length > 1);

	let groupId = $state<number | null>(null);
	let loaded = $state<{ group: Group; types: BillType[] } | null>(null);
	let form = $state<FormState | null>(null);
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);
	let switching = $state(false);
	let saving = $state(false);
	let errors = $state<Record<string, string>>({});
	let formEl = $state<HTMLElement>();

	let seq = 0;

	$effect(() => {
		const id = named?.id ?? data.groups[0]?.id ?? null;
		untrack(() => {
			// A refresh of the same group (the layout reloads the groups) keeps
			// the form and everything typed in it.
			if (id !== groupId) {
				loaded = null;
				form = null;
			}
			groupId = id;
			if (id != null) void load(id);
		});
	});

	async function load(id: number) {
		const s = ++seq;
		failure = null;
		try {
			const [me, group, types] = await Promise.all([
				loadMe(),
				call(api.GET('/groups/{groupId}', { params: { path: { groupId: id } } })),
				call(api.GET('/groups/{groupId}/bill-types', { params: { path: { groupId: id } } }))
			]);
			if (s !== seq) return;
			if (form && loaded?.group.id === id) {
				// The same group again: keep the whole form as typed.
				loaded = { group, types };
				return;
			}
			const next = defaults(me, group, types);
			// A group change keeps the amount, payee, date, and comment.
			if (form) {
				next.amount = form.amount;
				next.payee = form.payee;
				next.date = form.date;
				next.comment = form.comment;
			}
			loaded = { group, types };
			form = next;
			errors = {};
		} catch (err) {
			if (s === seq) failure = err;
		} finally {
			if (s === seq) switching = false;
		}
	}

	function pickGroup(e: Event) {
		const id = Number((e.currentTarget as HTMLSelectElement).value);
		groupId = id;
		switching = true;
		void load(id);
	}

	function retry() {
		if (groupId != null) void load(groupId);
	}

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function save() {
		if (saving || !form || !loaded) return;
		errors = validate(form);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		const g = loaded.group;
		try {
			const bill = await call(
				api.POST('/groups/{groupId}/bills', {
					params: { path: { groupId: g.id } },
					body: toInput(form, loaded.types)
				})
			);
			// A bill dated in a settled month counts in the next unsettled one:
			// Splits opens the month it went to.
			await goto(resolve(`/(app)/splits?group=${g.id}&month=${bill.month}`));
		} catch (e) {
			if (e instanceof ApiError && e.status === 422) errors = problemErrors(e.problem);
			else if (e instanceof ApiError && e.status === 404)
				errors = { top: 'This group is not available.' };
			else errors = { top: 'The bill could not be saved. Try again.' };
			void showErrors();
		} finally {
			saving = false;
		}
	}

	const typeChoices = $derived(
		loaded ? activeTypes(loaded.types).map((t) => ({ type: t, label: t.name })) : []
	);
</script>

<h1>Add bill</h1>

{#if data.groupsError}
	<Card>
		<LoadFailed
			text="Groups could not be loaded."
			error={data.groupsError}
			onretry={() => refreshAll()}
		/>
	</Card>
{:else if data.groups.length === 0}
	<Card>
		<p class="lead">Create a group to start splitting bills</p>
		<ButtonLink href={resolve('/(app)/groups/new')}>Create a group</ButtonLink>
	</Card>
{:else}
	<Card>
		<div class="stack" bind:this={formEl}>
			{#if pickable}
				<Field label="Group">
					{#snippet input({ id })}
						<select {id} value={groupId} onchange={pickGroup} disabled={switching || saving}>
							{#each data.groups as g (g.id)}
								<option value={g.id}>{g.name}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
			{/if}

			{#if failure != null}
				<LoadFailed text="This form could not be loaded." error={failure} onretry={retry} />
			{:else if !loaded || !form}
				<div class="stack" role="status" aria-label="Loading">
					{#each [1, 2, 3, 4, 5] as n (n)}
						<Skeleton class="sk-field" />
					{/each}
					<Skeleton class="sk-button" />
				</div>
			{:else if typeChoices.length === 0}
				<p class="lead">{loaded.group.name} has no bill types yet. Add one in group settings.</p>
				<div>
					<ButtonLink
						href={resolve('/(app)/groups/[id]/settings', { id: String(loaded.group.id) })}
					>
						Group settings
					</ButtonLink>
				</div>
			{:else}
				<BillForm
					bind:form={() => form!, (v) => (form = v)}
					members={loaded.group.members}
					payers={loaded.group.members}
					types={typeChoices}
					{errors}
					{saving}
					disabled={switching}
					focusAmount
					onsave={save}
				/>
			{/if}
		</div>
	</Card>
{/if}

<style>
	h1 {
		margin-bottom: var(--space-3);
	}
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.stack :global(.sk-field) {
		height: 64px;
	}
	.stack :global(.sk-button) {
		height: 44px;
	}
	@media (min-width: 768px) {
		.stack {
			max-width: 480px;
		}
	}
</style>
