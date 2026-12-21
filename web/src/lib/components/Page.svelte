<script lang="ts">
	import type { Snippet } from 'svelte';

	// A page's one surface: centered, at most 1280px wide, lighter than the
	// edge around it. Its header holds the title, one muted note line under
	// it, and the page's actions on the right. On a phone the surface fills
	// the screen. A narrow page, for a short message, is at most 560px wide.
	let {
		title,
		note,
		actions,
		narrow = false,
		children
	}: {
		title: string;
		note?: string;
		actions?: Snippet;
		narrow?: boolean;
		children: Snippet;
	} = $props();
</script>

<div class="surface" class:narrow>
	<header class="head">
		<div class="name">
			<h1>{title}</h1>
			{#if note}<p class="note">{note}</p>{/if}
		</div>
		{#if actions}<div class="actions">{@render actions()}</div>{/if}
	</header>
	{@render children()}
</div>

<style>
	.surface {
		max-width: 1280px;
		margin: 0 auto;
	}
	.surface.narrow {
		max-width: 560px;
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: var(--space-3);
		margin-bottom: var(--space-4);
	}
	/* The actions move under the name when they do not fit beside it. */
	.name {
		flex: 1 1 12rem;
		min-width: 0;
	}
	h1 {
		font-size: var(--text-xl);
		font-weight: 650;
		overflow-wrap: anywhere;
	}
	.note {
		margin: var(--space-1) 0 0;
		color: var(--muted);
		font-size: var(--text-sm);
		overflow-wrap: anywhere;
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		margin-left: auto;
		justify-content: flex-end;
		align-items: center;
		gap: var(--space-2);
	}
	@media (min-width: 768px) {
		.surface {
			padding: var(--space-5);
			border: 1px solid var(--border);
			border-radius: 14px;
			background: var(--surface);
		}
	}
</style>
