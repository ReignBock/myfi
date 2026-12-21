<script lang="ts">
	import { online } from '#lib/offline.ts';
	import Popup from './Popup.svelte';

	// A table row's actions: one "..." button, named for its row, opening a
	// popup of the row's actions. An action that needs the connection is
	// disabled offline, described by a "Needs a connection" hint.
	type Item = {
		label: string;
		/** Runs with the "..." button, for a confirmation that drops down from it. */
		onclick: (from: HTMLElement) => void;
		disabled?: boolean;
		needsConnection?: boolean;
	};
	let { label, items }: { label: string; items: Item[] } = $props();

	const uid = $props.id();
	const blocked = (item: Item) => !!item.needsConnection && !$online;
	let popup = $state<Popup>();
	let button = $state<HTMLButtonElement>();
	let open = $state(false);

	function choose(item: Item) {
		popup?.close();
		if (button) item.onclick(button);
	}
</script>

{#if items.length > 0}
	<button
		type="button"
		class="more"
		aria-label={label}
		aria-haspopup="dialog"
		aria-expanded={open}
		bind:this={button}
		onclick={() => {
			open = true;
			if (button) popup?.open(button);
		}}
	>
		<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
			<circle cx="5" cy="12" r="1.8" fill="currentColor" />
			<circle cx="12" cy="12" r="1.8" fill="currentColor" />
			<circle cx="19" cy="12" r="1.8" fill="currentColor" />
		</svg>
	</button>
	<Popup
		bind:this={popup}
		{label}
		heading={label.replace(/^Actions for /, '')}
		onclose={() => (open = false)}
	>
		<ul class="menu-list">
			{#each items as item (item.label)}
				<li>
					<button
						type="button"
						disabled={item.disabled || blocked(item)}
						aria-describedby={blocked(item) ? `${uid}-hint` : undefined}
						onclick={() => choose(item)}
					>
						{item.label}
					</button>
				</li>
			{/each}
		</ul>
		{#if items.some(blocked)}<p id="{uid}-hint" class="hint">Needs a connection</p>{/if}
	</Popup>
{/if}

<style>
	.hint {
		margin: 0;
		padding: 0 var(--space-3) var(--space-3);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.more {
		display: inline-grid;
		place-items: center;
		width: 36px;
		height: 36px;
		padding: 0;
		border: none;
		border-radius: var(--radius);
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	.more:hover {
		background: var(--surface2);
		color: var(--text);
	}
</style>
