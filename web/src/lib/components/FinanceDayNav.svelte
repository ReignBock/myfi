<script lang="ts">
	import { resolve } from '$app/paths';
	import { formatDate } from '#lib/dates.svelte.ts';
	import ButtonLink from './ButtonLink.svelte';

	// Moves between finance days: an arrow to the one before and one to the
	// one after, and Back to current on any other day than that. Back to
	// current sits left of the arrows, so the arrows keep their place. With no
	// day to go to an arrow is greyed, for the same reason.
	let { earlier, later, current }: { earlier?: string; later?: string; current: boolean } =
		$props();

	const base = resolve('/(app)/finance-day');
</script>

{#snippet arrow(name: string, on: string | undefined, d: string)}
	{#if on}
		<!-- eslint-disable svelte/no-navigation-without-resolve -- base is resolved -->
		<a
			class="menu-button"
			href="{base}?on={on}"
			aria-label="{name} finance day, {formatDate(on)}"
			title={formatDate(on)}
		>
			{@render icon(d)}
		</a>
		<!-- eslint-enable svelte/no-navigation-without-resolve -->
	{:else}
		<span class="menu-button none" aria-hidden="true">{@render icon(d)}</span>
	{/if}
{/snippet}

{#snippet icon(d: string)}
	<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
		<path {d} fill="none" stroke="currentColor" stroke-width="2" />
	</svg>
{/snippet}

<nav class="days" aria-label="Finance days">
	{#if !current}<ButtonLink variant="secondary" href={base}>Back to current</ButtonLink>{/if}
	{@render arrow('Earlier', earlier, 'M15 5l-7 7 7 7')}
	{@render arrow('Later', later, 'M9 5l7 7-7 7')}
</nav>

<style>
	.days {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.none,
	.none:hover {
		background: var(--surface);
		color: var(--muted);
		cursor: default;
		opacity: 0.5;
	}
</style>
