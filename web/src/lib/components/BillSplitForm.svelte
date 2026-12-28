<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { activeTypes, typePortions } from '#lib/billForm.ts';
	import {
		newSplit,
		splitFormOf,
		statusWords,
		type BillDue,
		type BillSplit,
		type SplitFormState
	} from '#lib/bills.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { loadLastGroup } from '#lib/lastGroup.ts';
	import ButtonLink from './ButtonLink.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import PortionsEditor from './PortionsEditor.svelte';
	import Skeleton from './Skeleton.svelte';

	// The fields that split a bill: the group, the bill type, who pays and the
	// percentages, for a new bill's form and a bill's own Split. The owner of
	// the form checks and sends them. Choosing a group reads its members and
	// bill types and starts its split over. A split that runs keeps its group.
	let {
		split = $bindable(),
		groups,
		meId,
		current,
		dues,
		firstGroup,
		errors,
		optional = false,
		disabled = false
	}: {
		split: SplitFormState | null;
		groups: { id: number; name: string }[];
		meId: number | undefined;
		/** The split the bill has now. */
		current?: BillSplit;
		/** The due dates a new split can start on, the newest first. */
		dues?: BillDue[];
		/** The group to start with. */
		firstGroup?: number | null;
		/** Messages by field, as validateSplit names them. */
		errors: Record<string, string>;
		/** The form can be saved with Split off. */
		optional?: boolean;
		disabled?: boolean;
	} = $props();

	type Loaded = {
		group: components['schemas']['Group'];
		types: components['schemas']['BillType'][];
	};

	let groupId = $state<number | null>(null);
	let loaded = $state.raw<Loaded | null>(null);
	let failure = $state<unknown>(null);
	let seq = 0;

	$effect(() => {
		untrack(() => {
			const wanted = split?.groupId ?? current?.groupId ?? firstGroup ?? loadLastGroup();
			const start = current?.groupId ?? groups.find((g) => g.id === wanted)?.id ?? groups[0]?.id;
			if (start != null) void pick(start);
		});
	});

	/** The due date a new split starts on until the person picks another: the next unpaid one. */
	const firstDue = $derived(
		dues?.findLast((d) => d.status === 'notPaid' || d.status === 'overdue') ?? dues?.[0]
	);

	async function pick(id: number) {
		const s = ++seq;
		groupId = id;
		loaded = null;
		failure = null;
		// What another group's split holds is never saved for this one.
		if (split?.groupId !== id) split = null;
		try {
			const path = { params: { path: { groupId: id } } };
			const [group, types] = await Promise.all([
				call(api.GET('/groups/{groupId}', path)),
				call(api.GET('/groups/{groupId}/bill-types', path))
			]);
			if (s !== seq) return;
			// The same group again, as when the form opens once more, keeps what was typed.
			if (split?.groupId !== id) {
				split = current
					? splitFormOf(current, group, types)
					: newSplit(group, types, meId, firstDue?.scheduledOn);
			}
			loaded = { group, types };
		} catch (e) {
			if (s === seq) failure = e;
		}
	}

	// The bill's own type stays on offer when it is archived: the split may keep it.
	const choices = $derived.by(() => {
		if (!loaded) return [];
		const list = activeTypes(loaded.types).map((t) => ({ id: t.id, label: t.name }));
		const own = loaded.types.find((t) => t.id === current?.billTypeId);
		if (own?.archived) list.push({ id: own.id, label: `${own.name} (archived)` });
		return list;
	});

	// Save cannot go on without what these states miss, so it says so here.
	const refused = $derived(!!(errors.split ?? errors.billTypeId));
	const orOff = $derived(optional ? ', or turn off Split.' : '.');

	// The percentages follow the bill type until the person changes them.
	function followType() {
		if (!split || !loaded || split.own) return;
		const type = loaded.types.find((t) => t.id === split!.billTypeId);
		split.portions = typePortions(type, loaded.group.members);
	}
</script>

{#snippet missing(text: string)}
	{#if refused}<p class="missing" role="alert" data-problem tabindex="-1">{text}</p>{/if}
{/snippet}

{#if groups.length === 0}
	<div class="none">
		<p>You are in no group yet. A group holds the people you split bills with.</p>
		<ButtonLink variant="secondary" href={resolve('/(app)/groups/new')}>Create a group</ButtonLink>
		{@render missing(`Create a group first${orOff}`)}
	</div>
{:else}
	{#if current || (dues && groups.length === 1)}
		<dl>
			<dt>Group</dt>
			<dd>{current?.groupName ?? groups[0]!.name}</dd>
		</dl>
	{/if}
	{#if !current && groups.length > 1}
		<Field label="Group" error={errors.groupId}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					value={groupId}
					{disabled}
					onchange={(e) => pick(Number(e.currentTarget.value))}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					{#each groups as g (g.id)}
						<option value={g.id}>{g.name}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
	{/if}

	{#if failure != null}
		<LoadFailed
			text="This group could not be loaded."
			error={failure}
			onretry={() => groupId != null && pick(groupId)}
		/>
		{@render missing(`The group is not loaded. Try again${orOff}`)}
	{:else if !loaded || !split}
		<div class="loading" role="status" aria-label="Loading the group">
			<Skeleton class="sk-field" />
			<Skeleton class="sk-field" />
		</div>
		{@render missing('The group is still loading. Save again in a moment.')}
	{:else if choices.length === 0}
		<div class="none">
			<p>{loaded.group.name} has no bill types yet. A bill type holds the usual percentages.</p>
			<ButtonLink
				variant="secondary"
				href={resolve('/(app)/groups/[id]/settings', { id: String(loaded.group.id) })}
			>
				Group settings
			</ButtonLink>
			{@render missing(`Add a bill type in Group settings first${orOff}`)}
		</div>
	{:else}
		<Field label="Bill type" error={errors.billTypeId}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					bind:value={split!.billTypeId}
					onchange={followType}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					{#each choices as t (t.id)}
						<option value={t.id}>{t.label}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		<Field label="Paid by" error={errors.payerId}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					bind:value={split!.payerId}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					{#each loaded!.group.members as p (p.id)}
						<option value={p.id}>{p.name}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		{#if !current && dues}
			<Field label="First due date to split" error={errors.fromOn}>
				{#snippet input({ id, describedby, invalid })}
					<select
						{id}
						bind:value={split!.fromOn}
						aria-describedby={describedby}
						aria-invalid={invalid}
					>
						{#each dues as d (d.scheduledOn)}
							<option value={d.scheduledOn}>
								{formatDate(d.dueOn)}, {statusWords[d.status].toLowerCase()}
							</option>
						{/each}
					</select>
				{/snippet}
			</Field>
		{/if}
		<label class="switch">
			<input type="checkbox" bind:checked={split.own} onchange={followType} />
			Change split for this bill
		</label>
		{#if split.own}
			<PortionsEditor
				members={loaded.group.members}
				bind:portions={split.portions}
				{errors}
				legend="Split for this bill"
			/>
		{/if}
	{/if}
{/if}

<style>
	p {
		margin: 0;
	}
	dl {
		display: grid;
		gap: var(--space-1);
		margin: 0;
	}
	dt {
		color: var(--muted);
		font-size: var(--text-xs);
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}
	.missing {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.none {
		display: grid;
		justify-items: start;
		gap: var(--space-3);
	}
	.loading {
		display: grid;
		gap: var(--space-3);
	}
	.loading :global(.sk-field) {
		height: 64px;
	}
	.switch {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 44px;
		cursor: pointer;
	}
	.switch input {
		width: 20px;
		height: 20px;
		margin: 0;
		accent-color: var(--accent);
	}
</style>
