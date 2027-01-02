<script lang="ts">
	import type { Snippet } from 'svelte';
	import { focusAfter } from '#lib/focusAfter.ts';
	import LevelIcon from './LevelIcon.svelte';

	// One line for something waiting on the person: its icon, a short
	// statement, and its button. tone is a warning, an alert, or an offer,
	// which has no icon. row drops the box, for a list of them. The button opens a popup, a tab or a screen with the
	// full list. body replaces the statement when it needs links or tags;
	// actions replaces the one button when there are more (Update the rate
	// and Dismiss). quiet is a prompt with nothing waiting, its button
	// greyed out ("Review 0 suggestions").
	let {
		text = '',
		action = '',
		popup = false,
		quiet = false,
		tone = 'warning',
		row = false,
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
		tone?: 'alert' | 'warning' | 'offer';
		row?: boolean;
		/** Greys out the button alone: it would bring the person where they already are. */
		disabled?: boolean;
		onclick?: (e: MouseEvent) => void;
		body?: Snippet;
		actions?: Snippet;
	} = $props();

	let element = $state<HTMLElement>();

	/** Call before the prompt goes: gives what moves the focus on once it is gone. */
	export function leaving(): () => Promise<void> {
		return focusAfter(element);
	}
</script>

<div class={['prompt', tone, { quiet, row }]} data-item bind:this={element}>
	<div class="text">
		{#if !quiet && tone !== 'offer'}<LevelIcon level={tone} />{/if}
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
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
	}
	.prompt.warning {
		border-color: color-mix(in srgb, var(--warning-edge) 40%, var(--border));
		background: color-mix(in srgb, var(--warning) 8%, var(--surface));
	}
	.prompt.alert {
		border-color: color-mix(in srgb, var(--needs) 50%, var(--border));
		background: color-mix(in srgb, var(--needs) 10%, var(--surface));
	}
	/* One of a list: a line under it instead of a box. */
	.prompt.row {
		border-width: 0 0 1px;
		border-color: var(--border);
		border-radius: 0;
		background: none;
	}
	.prompt.row:last-child {
		border-bottom: none;
	}
	@media (max-width: 767px) {
		.prompt.row {
			padding-inline: var(--space-1);
		}
	}
	.prompt.quiet {
		border-color: var(--border);
		background: var(--surface);
		color: var(--muted);
	}
	.text {
		display: flex;
		align-items: flex-start;
		gap: var(--space-2);
		min-width: 0;
		flex: 1 1 16rem;
	}
	/* A long name breaks instead of widening the page. */
	.text > div {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.text :global(p) {
		margin: 0;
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
