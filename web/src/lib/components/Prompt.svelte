<script lang="ts">
	import type { Snippet } from 'svelte';

	// One line for something waiting on the person: a dot, a short statement,
	// and its button. The button opens a popup, a tab or a screen with the
	// full list. body replaces the statement when it needs links or tags;
	// actions replaces the one button when there are more (Update the rate
	// and Dismiss). quiet is a prompt with nothing waiting, its button
	// greyed out ("Review 0 suggestions").
	let {
		text = '',
		action = '',
		popup = false,
		quiet = false,
		disabled = false,
		onclick,
		body,
		actions
	}: {
		text?: string;
		action?: string;
		/** The button opens a popup. */
		popup?: boolean;
		quiet?: boolean;
		/** Greys out the button alone: it would bring the person where they already are. */
		disabled?: boolean;
		onclick?: (e: MouseEvent) => void;
		body?: Snippet;
		actions?: Snippet;
	} = $props();
</script>

<div class="prompt" class:quiet>
	<div class="text">
		{#if !quiet}<span class="dot" aria-hidden="true"></span>{/if}
		<div>
			{#if body}{@render body()}{:else}<p>{text}</p>{/if}
		</div>
	</div>
	<div class="buttons">
		{#if actions}
			{@render actions()}
		{:else if action}
			<button
				type="button"
				aria-haspopup={popup ? 'dialog' : undefined}
				disabled={quiet || disabled}
				{onclick}
			>
				{action}
			</button>
		{/if}
	</div>
</div>

<style>
	.prompt {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-3);
		padding: var(--space-2) var(--space-3);
		border: 1px solid color-mix(in srgb, var(--attention) 40%, var(--border));
		border-radius: var(--radius);
		background: color-mix(in srgb, var(--attention) 8%, var(--surface));
	}
	.prompt.quiet {
		border-color: var(--border);
		background: var(--surface);
		color: var(--muted);
	}
	.text {
		display: flex;
		align-items: baseline;
		min-width: 0;
		flex: 1 1 16rem;
	}
	.text :global(p) {
		margin: 0;
	}
	.dot {
		flex: none;
		display: inline-block;
		width: 8px;
		height: 8px;
		margin-right: var(--space-2);
		border-radius: 50%;
		background: var(--attention);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-left: auto;
	}
	button {
		flex-shrink: 0;
		min-height: 36px;
		padding: 0 var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface2);
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 600;
		cursor: pointer;
	}
	button:hover:not(:disabled) {
		background: var(--border);
	}
	button:disabled {
		color: var(--muted);
		cursor: default;
	}
</style>
