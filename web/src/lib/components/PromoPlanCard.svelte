<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { planRows } from '#lib/promoPlan.ts';
	import Card from './Card.svelte';

	type PromoPlan = components['schemas']['PromoPlan'];

	// One 0% promotion's payoff plan, shown all the time: the end date, the
	// days left, the payoff date, the amount to pay off then, what is owed
	// today, and the back-interest if a balance is left at the end. Every
	// estimate carries its tag.
	let { plan, today }: { plan: PromoPlan; today: string } = $props();

	const uid = $props.id();
	const rows = $derived(planRows(plan, today));
	const estimated = $derived(plan.backInterestCents != null && !plan.backInterestFromLender);
</script>

<section aria-labelledby="{uid}-title">
	<Card>
		<h2 id="{uid}-title">Payoff plan: {plan.name}</h2>
		<dl>
			{#each rows as r (r.label)}
				<div class="row">
					<dt>{r.label}</dt>
					<dd>
						<span>{r.value}</span>
						{#if r.tag}<span class="tag">{r.tag}</span>{/if}
					</dd>
				</div>
			{/each}
		</dl>
		{#if estimated}
			<p class="muted">
				The estimate is interest on the purchase amount at the rate after the promotion, from the
				purchase date to the end date.
			</p>
		{/if}
	</Card>
</section>

<style>
	h2 {
		margin-bottom: var(--space-2);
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
	p {
		margin: var(--space-2) 0 0;
	}
	.muted {
		color: var(--muted);
		font-size: var(--text-xs);
	}
</style>
