<script lang="ts">
	import TagTip from './TagTip.svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { planRows } from '#lib/promoPlan.ts';

	type PromoPlan = components['schemas']['PromoPlan'];

	// One 0% promotion's payoff plan: the end date, the days left, the
	// payoff date, the amount to pay off then, what is owed today, and the
	// back-interest if a balance is left at the end. Every estimate carries
	// its tag. named shows the promotion's name as a heading, for a card
	// with several.
	let {
		plan,
		today,
		named = false
	}: { plan: PromoPlan; today: string; named?: boolean } = $props();

	const rows = $derived(planRows(plan, today));
</script>

<section aria-label="Payoff plan: {plan.name}">
	{#if named}<h3>{plan.name}</h3>{/if}
	<dl>
		{#each rows as r (r.label)}
			<div class="row">
				<dt>{r.label}</dt>
				<dd>
					<span>{r.value}</span>
					{#if r.tag}<TagTip tag={r.tag}><span class="tag">{r.tag}</span></TagTip>{/if}
				</dd>
			</div>
		{/each}
	</dl>
</section>

<style>
	section {
		max-width: 560px;
	}
	h3 {
		margin: 0 0 var(--space-2);
		font-size: var(--text-sm);
	}
	dl {
		margin: 0;
	}
	.row {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		gap: var(--space-1) var(--space-3);
		padding: var(--space-2) 0;
	}
	.row + .row {
		border-top: 1px solid var(--border);
	}
	dt {
		color: var(--muted);
	}
	dd {
		margin: 0;
		font-weight: 600;
		text-align: right;
	}
	.tag {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
</style>
