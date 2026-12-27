<script lang="ts">
	import type { Snippet } from 'svelte';
	import { online } from '#lib/offline.ts';

	// needsConnection marks a button that changes data on the server. Without
	// a connection it is disabled, and a visible hint, tied to it by
	// aria-describedby, says why. Buttons side by side can share one hint:
	// hint names its id, and the button shows none of its own.
	let {
		variant = 'primary',
		type = 'button',
		disabled = false,
		needsConnection = false,
		expanded,
		hint,
		popup = false,
		describedby,
		onclick,
		children
	}: {
		/** quiet: text only, for a minor action beside what it acts on. */
		variant?: 'primary' | 'secondary' | 'quiet';
		type?: 'button' | 'submit' | 'reset';
		disabled?: boolean;
		needsConnection?: boolean;
		/** For a button that shows and hides a part of the page. */
		expanded?: boolean;
		/** The id of a shared "Needs a connection" hint shown elsewhere. */
		hint?: string;
		/** The button opens a popup. */
		popup?: boolean;
		/** The id of a tip that says what the button does. */
		describedby?: string;
		onclick?: (e: MouseEvent) => void;
		children: Snippet;
	} = $props();

	const uid = $props.id();
	const blocked = $derived(needsConnection && !$online);
</script>

<!-- One button in both states, so it keeps focus when the connection drops.
	Online the wrapper adds no box, so the button lays out as before. -->
<span class={['wrap', { offline: blocked }]}>
	<button
		class={variant}
		{type}
		disabled={disabled || blocked}
		aria-describedby={blocked ? (hint ?? `${uid}-hint`) : describedby}
		aria-expanded={expanded}
		aria-haspopup={popup ? 'dialog' : undefined}
		{onclick}
	>
		{@render children()}
	</button>
	{#if blocked && !hint}
		<span id="{uid}-hint" class="hint">Needs a connection</span>
	{/if}
</span>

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
		background: var(--surface);
		color: var(--text);
		border-color: var(--border);
	}
	.quiet {
		min-height: 32px;
		padding: 0 var(--space-1);
		background: none;
		color: var(--accent);
		text-decoration: underline;
		text-underline-offset: 2px;
	}
	button:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.wrap {
		display: contents;
	}
	.wrap.offline {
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
