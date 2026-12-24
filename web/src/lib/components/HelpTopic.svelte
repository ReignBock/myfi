<script lang="ts">
	import ButtonLink from './ButtonLink.svelte';
	import { resolve } from '$app/paths';
	import type { Snippet } from 'svelte';
	import Page from './Page.svelte';

	// One help page: its title, then prose at a readable width (about 72
	// characters), then the way back to the index.
	let { title, children }: { title: string; children: Snippet } = $props();
</script>

<svelte:head><title>{title} - Help - myFi</title></svelte:head>

<Page {title}>
	<div class="prose">
		{@render children()}
		<p class="back">
			<ButtonLink variant="secondary" href={resolve('/(app)/help')}>Back to Help</ButtonLink>
		</p>
	</div>
</Page>

<style>
	.prose {
		max-width: 72ch;
		line-height: 1.6;
	}
	.prose :global(p),
	.prose :global(ul),
	.prose :global(ol) {
		margin: 0 0 var(--space-3);
	}
	.prose :global(ul),
	.prose :global(ol) {
		padding-left: var(--space-4);
	}
	.prose :global(li) {
		margin-bottom: var(--space-1);
	}
	.prose :global(h2) {
		margin: var(--space-5) 0 var(--space-2);
		font-size: var(--text-md);
		font-weight: 600;
	}
	.prose :global(h2:first-child) {
		margin-top: 0;
	}
	.back {
		margin: var(--space-4) 0 0;
	}
</style>
