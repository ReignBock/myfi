<script lang="ts">
	import TagTip from './TagTip.svelte';
	// One key figure, an item of Figures: a small label (a term), the value,
	// and at most one short note. A predicted or estimated value carries the
	// word after it. action is a link-styled button after the note, such as
	// Change on a savings rate; it opens a popup.
	let {
		label,
		value,
		tag,
		note,
		action,
		href
	}: {
		label: string;
		value: string;
		tag?: 'Estimate' | 'Expected';
		note?: string;
		action?: { label: string; onclick: (e: MouseEvent) => void };
		/** The label links here: the figure's section or screen. Resolved by the caller. */
		href?: string;
	} = $props();
</script>

<li class="figure">
	<dfn class="label">
		<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- the caller resolves href -->{#if href}<a
				{href}
			>
				{label}
			</a>{:else}{label}{/if}
	</dfn>
	<p class="value">
		<span>{value}</span>{#if tag}<TagTip {tag}><span class="tag">{tag}</span></TagTip>{/if}
	</p>
	{#if note || action}
		<p class="note">
			{note ?? ''}{#if action}<button
					type="button"
					class="link"
					class:spaced={!!note}
					aria-haspopup="dialog"
					onclick={action.onclick}
				>
					{action.label}
				</button>{/if}
		</p>
	{/if}
</li>

<style>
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
	.tag {
		display: inline-block;
		white-space: nowrap;
		margin-left: var(--space-2);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
		vertical-align: middle;
	}
	.note {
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
	@media (max-width: 767px) {
		.value {
			font-size: var(--text-lg);
		}
	}
</style>
