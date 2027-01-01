<script lang="ts">
	import { untrack } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		currentPortions,
		typeChoices,
		typePortions,
		type EntrySplitState
	} from '#lib/portions.ts';
	import Field from './Field.svelte';
	import PortionsEditor from './PortionsEditor.svelte';

	// How one payment of a group is split: its bill type, who paid it and the
	// percentages. Another bill type brings its own percentages. The owner of the
	// form checks and sends them.
	let {
		split = $bindable(),
		members,
		types,
		people,
		change,
		payer,
		errors,
		legend
	}: {
		split: EntrySplitState;
		/** The current members of its group. */
		members: components['schemas']['Person'][];
		types: components['schemas']['BillType'][];
		/** Names anyone in the split, also who has left the group. */
		people: components['schemas']['Person'][];
		/** The bill type and percentages can change. */
		change: boolean;
		/** Who paid can change. */
		payer: boolean;
		/** Messages by field: billTypeId, payerId, portions and portion-<personId>. */
		errors: Record<string, string>;
		legend: string;
	} = $props();

	// The type and payer it has now stay on offer, also when they are not for new ones.
	const { own, paid, portions } = untrack(() => ({
		own: split.billTypeId,
		paid: split.payerId,
		portions: split.portions.map((p) => ({ ...p }))
	}));
	const choices = $derived(typeChoices(types, own));
	const payers = $derived([
		...members,
		...people.filter((p) => p.id === paid && !members.some((m) => m.id === p.id))
	]);

	// Its own type brings back the percentages it opened with.
	function followType() {
		if (split.billTypeId === own) {
			split.portions = portions.map((p) => ({ ...p }));
			return;
		}
		const type = types.find((t) => t.id === split.billTypeId);
		split.portions = typePortions(type, members);
	}

	// A new split is for current members only: typing one drops who has left.
	function dropFormer() {
		if (split.portions.some((p) => p.former)) split.portions = currentPortions(split.portions);
	}
</script>

{#if change}
	<Field label="Bill type" error={errors.billTypeId}>
		{#snippet input({ id, describedby, invalid })}
			<select
				{id}
				bind:value={split.billTypeId}
				onchange={followType}
				aria-describedby={describedby}
				aria-invalid={invalid}
			>
				{#each choices as t (t.id)}<option value={t.id}>{t.label}</option>{/each}
			</select>
		{/snippet}
	</Field>
{/if}
{#if payer}
	<Field label="Paid by" error={errors.payerId}>
		{#snippet input({ id, describedby, invalid })}
			<select {id} bind:value={split.payerId} aria-describedby={describedby} aria-invalid={invalid}>
				{#each payers as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
			</select>
		{/snippet}
	</Field>
{/if}
{#if change}
	<div oninput={dropFormer}>
		<PortionsEditor {members} bind:portions={split.portions} {errors} {legend} />
	</div>
{/if}
