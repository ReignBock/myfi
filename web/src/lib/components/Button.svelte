<script lang="ts">
	import type { Snippet } from 'svelte';
	import { online } from '#lib/offline.ts';

	// needsConnection marks a button that changes data on the server. Without
	// a connection it is disabled, and a visible hint, tied to it by
	// aria-describedby, says why.
	let {
		variant = 'primary',
		type = 'button',
		disabled = false,
		needsConnection = false,
		onclick,
		children
	}: {
		variant?: 'primary' | 'secondary';
		type?: 'button' | 'submit' | 'reset';
		disabled?: boolean;
		needsConnection?: boolean;
		onclick?: (e: MouseEvent) => void;
		children: Snippet;
	} = $props();

	const uid = $props.id();
	const blocked = $derived(needsConnection && !$online);
</script>

{#if blocked}
	<span class="offline">
		<button class={variant} {type} disabled aria-describedby="{uid}-hint" {onclick}>
			{@render children()}
		</button>
		<span id="{uid}-hint" class="hint">Needs a connection</span>
	</span>
{:else}
	<button class={variant} {type} {disabled} {onclick}>{@render children()}</button>
{/if}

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
	.secondary {
		background: transparent;
		color: var(--text);
		border-color: var(--border);
	}
	button:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.offline {
		display: inline-flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-1);
	}
	.hint {
		color: var(--muted);
		font-size: var(--text-xs);
	}
</style>
