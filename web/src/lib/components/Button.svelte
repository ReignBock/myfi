<script lang="ts">
	import type { Snippet } from 'svelte';

	let {
		variant = 'primary',
		type = 'button',
		disabled = false,
		onclick,
		children
	}: {
		variant?: 'primary' | 'secondary' | 'danger';
		type?: 'button' | 'submit' | 'reset';
		disabled?: boolean;
		onclick?: (e: MouseEvent) => void;
		children: Snippet;
	} = $props();
</script>

<button class={variant} {type} {disabled} {onclick}>{@render children()}</button>

<style>
	button {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: 1px solid transparent;
		border-radius: var(--radius);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 600;
		cursor: pointer;
	}
	.primary {
		background: var(--accent);
		color: var(--on-accent);
	}
	/* For actions that remove something. Text contrast on --attention passes AA
	   in both themes: #111827 on #f59e0b and #ffffff on #b45309. */
	.danger {
		background: var(--attention);
		color: var(--on-accent);
	}
	.secondary {
		background: transparent;
		color: var(--text);
		border-color: var(--border);
	}
	button:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
</style>
