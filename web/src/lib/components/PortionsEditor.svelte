<script lang="ts">
	import { portionsTotal, type PortionText } from '#lib/billForm.ts';
	import { formatBp } from '#lib/money.ts';
	import Field from './Field.svelte';

	// One percent field per member, and the live total. The total shows in the
	// attention color, with the error, until it reaches 100%. errors holds the
	// form's messages: portion-<personId> for one field and portions for all.
	let {
		members,
		portions = $bindable(),
		errors,
		legend = 'Split for this bill'
	}: {
		members: { id: number; name: string }[];
		portions: PortionText[];
		errors: Record<string, string>;
		legend?: string;
	} = $props();

	const uid = $props.id();
	const total = $derived(portionsTotal(portions));
	const message = $derived(
		errors.portions ?? (total !== 10000 ? 'The percentages must add up to 100%.' : '')
	);

	function nameOf(id: number): string {
		return members.find((m) => m.id === id)?.name ?? 'Someone';
	}
</script>

<fieldset aria-describedby="{uid}-total">
	<legend>{legend}</legend>
	<div class="fields">
		{#each portions as p, i (p.personId)}
			{#if p.former}
				<!-- Someone who left the group: the share is shown, not editable. -->
				<p class="former">
					<span class="who">{p.former}, no longer in the group</span>
					<span class="value">{p.percent}%</span>
				</p>
			{:else}
				<Field label={nameOf(p.personId)} error={errors[`portion-${p.personId}`]}>
					{#snippet input({ id, describedby, invalid })}
						<span class="pct">
							<input
								{id}
								type="text"
								inputmode="decimal"
								autocomplete="off"
								bind:value={portions[i]!.percent}
								aria-describedby={describedby}
								aria-invalid={invalid}
							/>
							<span aria-hidden="true">%</span>
						</span>
					{/snippet}
				</Field>
			{/if}
		{/each}
	</div>
	<p id="{uid}-total" class="total" class:off={total !== 10000} aria-live="polite">
		<span>Total {formatBp(total)}</span>
		{#if message}
			<span class="error">{message}</span>
		{/if}
	</p>
</fieldset>

<style>
	fieldset {
		margin: 0;
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	legend {
		padding: 0 var(--space-1);
		font-size: var(--text-xs);
		color: var(--muted);
	}
	.fields {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
		gap: var(--space-3);
	}
	.pct {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.pct input {
		width: 100%;
		min-width: 0;
	}
	.former {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		margin: 0;
	}
	.who {
		font-size: var(--text-xs);
		color: var(--muted);
	}
	.value {
		display: flex;
		align-items: center;
		min-height: 44px;
	}
	.total {
		display: flex;
		flex-direction: column;
		margin: var(--space-3) 0 0;
		font-weight: 600;
	}
	.off {
		color: var(--attention);
	}
	.error {
		font-size: var(--text-xs);
		font-weight: 400;
	}
</style>
