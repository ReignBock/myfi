<script lang="ts">
	import type { Tag } from '#lib/overview.ts';

	// Small coloured bubbles after a name, one per fact about it (accountTags),
	// or before an amount (before). Each tone has its own colour; Hidden is an
	// outline only.
	let {
		tags,
		label = 'Tags',
		before = false
	}: { tags: Tag[]; label?: string; before?: boolean } = $props();
</script>

<ul class="tags" class:before aria-label={label}>
	{#each tags as t (t.text)}
		<li class="tag {t.tone}">{t.text}</li>
	{/each}
</ul>

<style>
	.tags {
		display: inline-flex;
		flex-wrap: wrap;
		gap: var(--space-1);
		margin: 0 0 0 var(--space-2);
		padding: 0;
		list-style: none;
		vertical-align: middle;
	}
	.tags.before {
		margin: 0 var(--space-2) 0 0;
	}
	.tag {
		--c: var(--muted);
		padding: 0 var(--space-2);
		border: 1px solid transparent;
		border-radius: 999px;
		background: color-mix(in srgb, var(--c) 16%, var(--surface));
		color: var(--c);
		font-size: var(--text-xs);
		font-weight: 500;
		line-height: 1.5;
		white-space: nowrap;
	}
	.synced {
		--c: var(--tag-synced);
	}
	.manual {
		--c: var(--tag-manual);
	}
	.shared {
		--c: var(--tag-shared);
	}
	.predicted {
		--c: var(--tag-predicted);
		font-weight: 600;
	}
	.hidden {
		border-color: var(--border);
		background: transparent;
	}
	@media (max-width: 767px) {
		.tags:not(.before) {
			display: flex;
			margin: var(--space-1) 0 0;
		}
	}
</style>
