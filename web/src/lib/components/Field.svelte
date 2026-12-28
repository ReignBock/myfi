<script lang="ts">
	import type { Snippet } from 'svelte';
	import { withCents } from '#lib/money.ts';
	import type { HelpPart } from '#lib/account.ts';
	import HelpTip from './HelpTip.svelte';

	// The input goes in the snippet. It receives the ids to put on the input:
	// `id` for the label and `describedby` for the error text. `inline` puts
	// the label on the left of the input, in a fixed column, so a list of
	// fields reads like the label and value rows of a details list. A field for
	// an amount fills in the cents when it loses focus: "12" becomes "12.00".
	let {
		label,
		error = '',
		inline = false,
		unit,
		help,
		note,
		input
	}: {
		label: string;
		error?: string;
		inline?: boolean;
		/**
		 * The unit the value is in: "$" shows before it. "%", "days", "months" and
		 * the code of another currency show after it.
		 */
		unit?: string;
		/** What the field is for, in a "?" beside its label. */
		help?: HelpPart[];
		/** A line under the box, read out with the field. */
		note?: string;
		input: Snippet<[{ id: string; describedby: string | undefined; invalid: boolean }]>;
	} = $props();

	const uid = $props.id();
	const id = `${uid}-input`;
	const errorId = `${uid}-error`;
	const noteId = `${uid}-note`;
	const describedby = $derived(
		[note && noteId, error && errorId].filter(Boolean).join(' ') || undefined
	);

	const amount = $derived(unit !== undefined && !['%', 'days', 'months'].includes(unit));

	// The input's own input event carries the new value to its bind:value.
	function fillCents(e: FocusEvent) {
		const el = e.target;
		if (!(el instanceof HTMLInputElement)) return;
		const v = withCents(el.value);
		if (v === el.value) return;
		el.value = v;
		el.dispatchEvent(new Event('input', { bubbles: true }));
	}
</script>

<div class={['field', { inline }]}>
	{#if help}
		<span class="label-row"><label for={id}>{label}</label><HelpTip {label} parts={help} /></span>
	{:else}
		<label for={id}>{label}</label>
	{/if}
	{#if unit}
		<span
			class={[
				'unit',
				{
					dollar: unit === '$',
					percent: unit === '%',
					days: unit === 'days',
					months: unit === 'months',
					code: amount && unit !== '$'
				}
			]}
			onfocusout={amount ? fillCents : undefined}
		>
			{@render input({ id, describedby, invalid: !!error })}
			<span class="mark" aria-hidden="true">{unit}</span>
		</span>
	{:else}
		{@render input({ id, describedby, invalid: !!error })}
	{/if}
	{#if note}<p class="note" id={noteId}>{note}</p>{/if}
	{#if error}
		<p class="error" id={errorId} role="alert">{error}</p>
	{/if}
</div>

<style>
	.field {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
	}
	label {
		font-size: var(--text-xs);
		color: var(--muted);
	}
	/* As tall as a bare label, so the "?" does not push this field's box
	   below its neighbours'. */
	.label-row {
		display: flex;
		align-items: center;
		gap: var(--space-1);
		height: calc(var(--text-xs) * 1.5);
	}
	.inline {
		display: grid;
		grid-template-columns: 12rem minmax(0, 1fr);
		align-items: center;
		column-gap: var(--space-3);
		row-gap: var(--space-1);
	}
	.inline label {
		font-size: var(--text-sm);
	}
	.inline .note,
	.inline .error {
		grid-column: 2;
	}
	@media (max-width: 480px) {
		.inline {
			grid-template-columns: minmax(0, 1fr);
		}
		.inline .note,
		.inline .error {
			grid-column: 1;
		}
	}
	.note {
		margin: 0;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.error {
		margin: 0;
		font-size: var(--text-xs);
		color: var(--attention);
	}
	.field :global(input),
	.field :global(select),
	.field :global(textarea) {
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		font: inherit;
	}
	/* The unit sits inside the input's box, in the muted colour. */
	.unit {
		position: relative;
		display: flex;
	}
	.unit :global(input) {
		flex: 1;
		min-width: 0;
	}
	.mark {
		position: absolute;
		top: 50%;
		transform: translateY(-50%);
		color: var(--muted);
		pointer-events: none;
	}
	.dollar .mark {
		left: var(--space-3);
	}
	.dollar :global(input) {
		padding-left: calc(var(--space-3) + 1ch + var(--space-1));
	}
	.percent .mark {
		right: var(--space-3);
	}
	.percent :global(input) {
		padding-right: calc(var(--space-3) + 1.5ch + var(--space-1));
	}
	.days .mark,
	.months .mark,
	.code .mark {
		right: var(--space-3);
	}
	.code .mark {
		max-width: 5ch;
		overflow: hidden;
	}
	.code :global(input) {
		padding-right: calc(var(--space-3) + 5ch + var(--space-1));
	}
	.days :global(input) {
		padding-right: calc(var(--space-3) + 4ch + var(--space-1));
	}
	.months :global(input) {
		padding-right: calc(var(--space-3) + 6ch + var(--space-1));
	}
	.field :global([aria-invalid='true']) {
		border-color: var(--attention);
	}
</style>
