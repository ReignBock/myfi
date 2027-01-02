<script lang="ts">
	import Skeleton from './Skeleton.svelte';
	import WordTag from './WordTag.svelte';
	import HelpTip from './HelpTip.svelte';
	import type { HelpPart } from '#lib/account.ts';
	// One key figure, an item of Figures: a small label (a term), the value,
	// and at most one short note. A predicted or estimated value carries the
	// word after it. action is a link-styled button after the note, such as
	// Change on a savings rate; it opens a popup. help puts a "?" after the
	// label that says what the figure means.
	let {
		label,
		value,
		tag,
		note,
		action,
		href,
		overdue = false,
		loading = false,
		help
	}: {
		label: string;
		value: string;
		tag?: 'Estimate' | 'Expected';
		note?: string;
		action?: { label: string; onclick: (e: MouseEvent) => void };
		/** The label links here: the figure's section or screen. Resolved by the caller. */
		href?: string;
		/** The value is overdue: a red "!" goes before it. */
		overdue?: boolean;
		/** The value is still to come: a skeleton holds its place. */
		loading?: boolean;
		help?: HelpPart[];
	} = $props();
</script>

<li class="figure">
	<dfn class={['label', { asks: !!help }]}>
		<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- the caller resolves href -->{#if href}<a
				{href}
			>
				{label}
			</a>{:else if help}<span class="words">{label}</span>{:else}{label}{/if}{#if help}<HelpTip
				{label}
				parts={help}
				inline
			/>{/if}
	</dfn>
	{#if loading}
		<div class="value" role="status" aria-label="Loading"><Skeleton class="figure-value" /></div>
	{:else}
		<p class="value">
			{#if overdue}<span class="needs" role="img" aria-label="Overdue">!</span>{/if}<span>
				{value}
			</span>{#if tag}<WordTag {tag} />{/if}
		</p>
	{/if}
	{#if note || action}
		<p class="note">
			{note ?? ''}{#if action}<button
					type="button"
					class={['link', { spaced: !!note }]}
					aria-haspopup="dialog"
					onclick={action.onclick}
				>
					{action.label}
				</button>{/if}
		</p>
	{/if}
</li>

<style>
	/* Overdue: the red "!" circle the overdue amounts due have. */
	.needs {
		display: inline-grid;
		place-items: center;
		width: 18px;
		height: 18px;
		margin-right: var(--space-2);
		border-radius: 50%;
		background: var(--needs);
		color: var(--on-needs);
		font-size: var(--text-xs);
		font-weight: 800;
		line-height: 1;
		vertical-align: middle;
	}
	.figure {
		min-width: 0;
		padding: var(--space-3);
	}
	p {
		margin: 0;
	}
	.label {
		display: block;
		font-style: normal;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	/* The words keep the room of the "?" free after them and it takes none of its
	   own, so it never goes to a line alone. */
	.asks a,
	.words {
		padding-right: 22px;
	}
	.asks > :global(.help-tip) {
		margin-left: -25px;
	}
	.label a {
		color: inherit;
		text-decoration: none;
	}
	.label a:hover {
		color: var(--text);
		text-decoration: underline;
	}
	.value {
		margin-top: var(--space-1);
		font-size: var(--text-xl);
		font-weight: 650;
		font-variant-numeric: tabular-nums;
		overflow-wrap: anywhere;
	}
	/* As tall as a value and its note, so nothing moves when they come. */
	.value :global(.figure-value) {
		height: 58px;
		max-width: 120px;
	}
	.note {
		overflow-wrap: anywhere;
		margin-top: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.link {
		padding: 0;
		border: 0;
		background: none;
		color: var(--accent);
		font: inherit;
		font-weight: 600;
		cursor: pointer;
	}
	.link.spaced {
		margin-left: var(--space-2);
	}
	.link:hover {
		text-decoration: underline;
	}
	/* Figures side by side share their lines, so the values line up when one
	   label takes two. */
	@media (max-width: 1023px) {
		.figure {
			display: grid;
			grid-row: span 3;
			grid-template-rows: subgrid;
			row-gap: 0;
		}
		.value {
			font-size: var(--text-lg);
		}
		/* A tag goes on a line of its own. */
		.value :global(.figure-value) {
			height: 80px;
		}
	}
</style>
