<script lang="ts">
	import type { Snippet } from 'svelte';

	// The input goes in the snippet. It receives the ids to put on the input:
	// `id` for the label and `describedby` for the error text.
	let {
		label,
		error = '',
		input
	}: {
		label: string;
		error?: string;
		input: Snippet<[{ id: string; describedby: string | undefined; invalid: boolean }]>;
	} = $props();

	const uid = $props.id();
	const id = `${uid}-input`;
	const errorId = `${uid}-error`;
</script>

<div class="field">
	<label for={id}>{label}</label>
	{@render input({ id, describedby: error ? errorId : undefined, invalid: !!error })}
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
	.field :global([aria-invalid='true']) {
		border-color: var(--attention);
	}
</style>
