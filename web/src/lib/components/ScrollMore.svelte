<script lang="ts">
	import Button from './Button.svelte';
	import Skeleton from './Skeleton.svelte';

	// The end of a list that has more pages. It asks for the next page when it
	// comes within a screen or so of view, or in a popup, which scrolls inside
	// itself, when it shows. Only a failed load shows a button.
	let {
		loading,
		failed,
		what,
		onmore
	}: {
		loading: boolean;
		failed: boolean;
		/** What the list holds: "changes" or "entries". */
		what: string;
		onmore: () => void;
	} = $props();

	function whenNear(end: HTMLElement) {
		const watch = new IntersectionObserver(
			(seen) => {
				if (seen.some((x) => x.isIntersecting)) onmore();
			},
			{ rootMargin: '0px 0px 600px 0px' }
		);
		watch.observe(end);
		return () => watch.disconnect();
	}
</script>

{#if failed}
	<div class="failed">
		<p role="alert">More {what} could not be loaded.</p>
		<Button variant="secondary" onclick={onmore}>Try again</Button>
	</div>
{:else if loading}
	<div class="loading" role="status" aria-label="Loading more {what}">
		<Skeleton class="line" />
		<Skeleton class="line" />
	</div>
{:else}
	<!-- Made anew after each page, so a page too short to fill the screen loads the next. -->
	<div class="end" {@attach whenNear}></div>
{/if}

<style>
	.failed,
	.loading {
		display: grid;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
	.failed {
		justify-items: start;
	}
	p {
		margin: 0;
		color: var(--attention);
	}
	.loading :global(.line) {
		height: var(--space-5);
	}
	.end {
		height: 1px;
	}
</style>
