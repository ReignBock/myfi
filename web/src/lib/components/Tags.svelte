<script lang="ts">
	import type { Tag } from '#lib/overview.ts';
	import TagTip from './TagTip.svelte';

	// Small coloured bubbles after a name, one per fact about it (accountTags),
	// before an amount (before), or on a line of their own (start). Each tone
	// has its own colour; Hidden is an outline. Each says what it means on
	// hover, focus or tap (TagTip).
	let {
		tags,
		label = 'Tags',
		before = false,
		start = false
	}: { tags: Tag[]; label?: string; before?: boolean; start?: boolean } = $props();
</script>

<ul class="tags" class:before class:start aria-label={label}>
	{#each tags as t (t.text)}
		<li class="tag {t.tone}"><TagTip tag={t.text} tone={t.tone}>{t.text}</TagTip></li>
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
	.tags.start {
		display: flex;
		margin: 0;
	}
	.tag {
		--c: var(--tag-kind);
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
	.bank {
		--c: var(--tag-bank);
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
	.estimate {
		--c: var(--tag-estimate);
		font-weight: 600;
	}
	.currency {
		--c: var(--tag-currency);
	}
	.past {
		--c: var(--tag-shared);
	}
	.current {
		--c: var(--tag-kind);
	}
	.upcoming {
		--c: var(--tag-synced);
	}
	.hidden {
		--c: var(--tag-hidden);
		border-color: var(--c);
		background: transparent;
	}
	@media (max-width: 767px) {
		.tags:not(.before, .start) {
			display: flex;
			margin: var(--space-1) 0 0;
		}
	}
</style>
