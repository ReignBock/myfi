<script lang="ts">
	import { tagHelp } from '#lib/tagHelp.ts';
	import type { StatusWord } from '#lib/overview.ts';
	import HelpTip from './HelpTip.svelte';

	// A coloured bubble for a word about an amount: Estimate, Expected, where an
	// amount due stands, or Automatic on a payment that myFi linked. It says what
	// it means on hover, focus or tap. text shows in place of the word ("$50 paid"
	// for Part paid). before puts it left of the amount, so right-aligned amounts
	// line up.
	let {
		tag,
		text = tag,
		before = false
	}: {
		tag: StatusWord | 'Estimate' | 'Expected' | 'Automatic';
		text?: string;
		before?: boolean;
	} = $props();

	const tones = {
		Estimate: 'estimate',
		Expected: 'estimate',
		Overdue: 'overdue',
		'Not paid yet': 'open',
		'Part paid': 'part',
		Covered: 'covered',
		Automatic: 'automatic'
	} as const;
</script>

<span class={['tag', tones[tag], { before }]}>
	<HelpTip label={text} parts={tagHelp(tag) ?? []}>{text}</HelpTip>
</span>

<style>
	.tag {
		--c: var(--tag-estimate);
		display: inline-block;
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border-radius: 999px;
		background: color-mix(in srgb, var(--c) 16%, var(--surface));
		color: var(--c);
		font-size: var(--text-xs);
		font-weight: 600;
		line-height: 1.6;
		white-space: nowrap;
		vertical-align: middle;
	}
	.before {
		margin: 0 var(--space-2) 0 0;
	}
	.overdue {
		--c: var(--needs);
	}
	.open {
		--c: var(--tag-synced);
	}
	.part {
		--c: var(--tag-manual);
	}
	.covered {
		--c: var(--tag-kind);
	}
	.automatic {
		--c: var(--tag-hidden);
	}
</style>
