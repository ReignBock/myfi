<script lang="ts">
	import { monthLabel } from '#lib/months.ts';
	import Button from './Button.svelte';
	import Skeleton from './Skeleton.svelte';

	// The month pill. It opens a list of the group's months; picking one calls
	// onpick. months is null while the list loads; failed shows Try again.
	let {
		month,
		months,
		failed,
		onpick,
		onretry
	}: {
		month: string;
		months: string[] | null;
		failed: boolean;
		onpick: (month: string) => void;
		onretry: () => void;
	} = $props();

	let open = $state(false);
	let root = $state<HTMLElement>();
	let pill = $state<HTMLButtonElement>();

	function pick(m: string) {
		open = false;
		pill?.focus();
		onpick(m);
	}

	function outside(e: MouseEvent) {
		if (open && root && !root.contains(e.target as Node)) open = false;
	}

	function key(e: KeyboardEvent) {
		if (open && e.key === 'Escape') {
			open = false;
			pill?.focus();
		}
	}
</script>

<svelte:window onclick={outside} onkeydown={key} />

<div class="picker" bind:this={root}>
	<button
		class="pill"
		type="button"
		bind:this={pill}
		aria-expanded={open}
		aria-controls="month-list"
		aria-label="Choose a month. Showing {monthLabel(month)}"
		onclick={() => (open = !open)}
	>
		{monthLabel(month)}
		<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
			<path d="M6 9l6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" />
		</svg>
	</button>
	{#if open}
		<div class="panel" id="month-list">
			{#if failed}
				<p>Months could not be loaded.</p>
				<Button variant="secondary" onclick={onretry}>Try again</Button>
			{:else if months === null}
				<div role="status" aria-label="Loading months">
					<Skeleton class="row" />
					<Skeleton class="row" />
				</div>
			{:else}
				<ul>
					{#each months as m (m)}
						<li>
							<button
								type="button"
								aria-current={m === month ? 'true' : undefined}
								onclick={() => pick(m)}
							>
								{monthLabel(m)}
							</button>
						</li>
					{/each}
				</ul>
			{/if}
		</div>
	{/if}
</div>

<style>
	.picker {
		position: relative;
	}
	.pill {
		min-height: 44px;
		min-width: 44px;
		padding: var(--space-1) var(--space-2);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 600;
		cursor: pointer;
	}
	.panel {
		position: absolute;
		right: 0;
		top: calc(100% + var(--space-1));
		z-index: 2;
		width: 200px;
		max-height: 320px;
		overflow-y: auto;
		padding: var(--space-2);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
	}
	.panel p {
		margin: 0 0 var(--space-2);
		color: var(--muted);
	}
	.panel :global(.row) {
		height: var(--space-5);
		margin-bottom: var(--space-1);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li button {
		display: block;
		width: 100%;
		min-height: 44px;
		padding: var(--space-2);
		border: 0;
		border-radius: var(--radius);
		background: transparent;
		color: var(--text);
		font: inherit;
		text-align: left;
		cursor: pointer;
	}
	li button[aria-current='true'] {
		background: var(--accent);
		color: var(--on-accent);
		font-weight: 600;
	}
</style>
