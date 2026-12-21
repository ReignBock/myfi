<script lang="ts">
	import type { Snippet } from 'svelte';

	// One key figure: a small label, the value, and at most one short note.
	// A predicted or estimated value carries the word after it.
	let {
		label,
		value,
		tag,
		note
	}: {
		label: string;
		value: string;
		tag?: 'Predicted' | 'Estimate';
		note?: Snippet;
	} = $props();
</script>

<div class="figure">
	<p class="label">{label}</p>
	<p class="value">
		{value}{#if tag}<span class="tag">{tag}</span>{/if}
	</p>
	{#if note}<p class="note">{@render note()}</p>{/if}
</div>

<style>
	.figure {
		min-width: 0;
		padding: var(--space-3);
	}
	p {
		margin: 0;
	}
	.label {
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.value {
		margin-top: var(--space-1);
		font-size: var(--text-xl);
		font-weight: 650;
		font-variant-numeric: tabular-nums;
		overflow-wrap: anywhere;
	}
	.tag {
		margin-left: var(--space-2);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
		vertical-align: middle;
	}
	.note {
		margin-top: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	@media (max-width: 767px) {
		.value {
			font-size: var(--text-lg);
		}
	}
</style>
