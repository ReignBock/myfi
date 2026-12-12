<script lang="ts">
	import { resolve } from '$app/paths';
	import type { Snippet } from 'svelte';
	import Card from './Card.svelte';

	let { title, children }: { title: string; children: Snippet } = $props();
</script>

<svelte:head><title>{title} - Help - myFi</title></svelte:head>

<h1>{title}</h1>
<Card>
	<div class="prose">{@render children()}</div>
	<p class="back"><a href={resolve('/(app)/help')}>Back to Help</a></p>
</Card>

<style>
	.prose :global(p),
	.prose :global(ul),
	.prose :global(ol) {
		margin: 0 0 var(--space-2);
	}
	.prose :global(ul),
	.prose :global(ol) {
		padding-left: var(--space-4);
	}
	.prose :global(li) {
		margin-bottom: var(--space-1);
	}
	.prose :global(h2) {
		margin: var(--space-3) 0 var(--space-2);
	}
	.prose :global(h2:first-child) {
		margin-top: 0;
	}
	.back {
		margin: var(--space-3) 0 0;
	}
</style>
