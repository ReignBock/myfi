<script lang="ts">
	import { resolve } from '$app/paths';
	import { formatDate } from '#lib/dates.svelte.ts';
	import ButtonLink from './ButtonLink.svelte';
	import StepArrow from './StepArrow.svelte';

	// Moves between finance days: an arrow to the one before and one to the
	// one after, and Back to current on any other day than that. Back to
	// current sits left of the arrows, so the arrows keep their place. With no
	// day to go to an arrow is greyed, for the same reason.
	let { earlier, later, current }: { earlier?: string; later?: string; current: boolean } =
		$props();

	const base = resolve('/(app)/finance-day');
</script>

{#snippet arrow(to: 'earlier' | 'later', on: string | undefined)}
	<StepArrow
		{to}
		href={on && `${base}?on=${on}`}
		label="{to === 'earlier' ? 'Earlier' : 'Later'} finance day, {on ? formatDate(on) : ''}"
		title={on ? formatDate(on) : ''}
	/>
{/snippet}

<nav class="days" aria-label="Finance days">
	{#if !current}<ButtonLink variant="secondary" href={base}>Back to current</ButtonLink>{/if}
	{@render arrow('earlier', earlier)}
	{@render arrow('later', later)}
</nav>

<style>
	.days {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
</style>
