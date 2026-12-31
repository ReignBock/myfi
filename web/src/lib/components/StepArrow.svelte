<script lang="ts">
	// An arrow to the earlier or the later of what a screen shows one at a time,
	// such as a month. With nowhere to go it is greyed, so it keeps its place.
	let {
		to,
		href,
		label,
		title
	}: {
		to: 'earlier' | 'later';
		/** Resolved by the caller. Undefined when there is nowhere to go. */
		href: string | undefined;
		label: string;
		title: string;
	} = $props();
</script>

{#snippet icon()}
	<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
		<path
			d={to === 'earlier' ? 'M15 5l-7 7 7 7' : 'M9 5l7 7-7 7'}
			fill="none"
			stroke="currentColor"
			stroke-width="2"
		/>
	</svg>
{/snippet}

{#if href}
	<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- the caller resolves href -->
	<a class="menu-button" {href} aria-label={label} {title}>{@render icon()}</a>
{:else}
	<span class="menu-button none" aria-hidden="true">{@render icon()}</span>
{/if}

<style>
	.none,
	.none:hover {
		background: var(--surface);
		color: var(--muted);
		cursor: default;
		opacity: 0.5;
	}
</style>
