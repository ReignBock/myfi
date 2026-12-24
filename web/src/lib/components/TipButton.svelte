<script lang="ts">
	import type { Snippet } from 'svelte';

	// An icon button whose name shows as a tip when a mouse hovers it or the
	// keyboard focuses it. The tip is a popover, so a table cell or a popup
	// never clips it. A click runs onclick; the icon is the children.
	let {
		label,
		onclick,
		children
	}: { label: string; onclick: (e: MouseEvent) => void; children: Snippet } = $props();

	const id = $props.id();
	let button = $state<HTMLButtonElement>();
	let tip = $state<HTMLElement>();
	let shown = $state(false);

	$effect(() => {
		if (!tip || !button) return;
		if (!shown) {
			if (tip.matches(':popover-open')) tip.hidePopover();
			return;
		}
		if (!tip.matches(':popover-open')) tip.showPopover();
		const r = button.getBoundingClientRect();
		const gap = 8;
		const left = r.left + r.width / 2 - tip.offsetWidth / 2;
		tip.style.left = `${Math.max(gap, Math.min(left, window.innerWidth - tip.offsetWidth - gap))}px`;
		const below = r.bottom + gap;
		tip.style.top =
			below + tip.offsetHeight > window.innerHeight - gap
				? `${Math.max(gap, r.top - gap - tip.offsetHeight)}px`
				: `${below}px`;
	});
</script>

<button
	type="button"
	class="tip-button"
	aria-label={label}
	aria-describedby="{id}-tip"
	bind:this={button}
	onclick={(e) => {
		shown = false;
		onclick(e);
	}}
	onpointerenter={(e) => (shown = e.pointerType === 'mouse')}
	onpointerleave={() => (shown = false)}
	onfocus={() => (shown = !!button?.matches(':focus-visible'))}
	onblur={() => (shown = false)}
	onkeydown={(e) => {
		if (e.key === 'Escape' && shown) {
			e.stopPropagation();
			shown = false;
		}
	}}
>
	{@render children()}
</button>
<span id="{id}-tip" class="tip" role="tooltip" popover="manual" bind:this={tip}>{label}</span>

<style>
	.tip-button {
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
	.tip-button:hover {
		background: var(--surface2);
		color: var(--text);
	}
	.tip {
		position: fixed;
		inset: auto;
		max-width: min(320px, calc(100vw - 16px));
		margin: 0;
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface2);
		box-shadow: 0 8px 24px rgb(0 0 0 / 0.25);
		color: var(--text);
		font-size: var(--text-sm);
		line-height: 1.45;
		text-align: left;
		white-space: normal;
	}
</style>
