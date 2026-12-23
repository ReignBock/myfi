<script lang="ts">
	import TagTip from './TagTip.svelte';
	import Button from './Button.svelte';
	import PromotionEditForm from './PromotionEditForm.svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { planRows, promotionRows } from '#lib/promoPlan.ts';

	type PromoPlan = components['schemas']['PromoPlan'];
	type Promotion = components['schemas']['Promotion'];

	// One 0% promotion's payoff plan: the end date, the days left, the
	// payoff date, the amount to pay off then, what is owed today, and the
	// back-interest if a balance is left at the end. Every estimate carries
	// its tag. named shows the promotion's name as a section heading, for a
	// card's Promotions tab. A promotion inside a card also shows its
	// purchase, payment and later rate first, and offers Edit promotion
	// (its name and payoff) with edit rights.
	let {
		plan,
		today,
		named = false,
		promotion,
		accountId = 0,
		editable = false,
		onsaved = async () => {}
	}: {
		plan: PromoPlan;
		today: string;
		named?: boolean;
		promotion?: Promotion;
		accountId?: number;
		editable?: boolean;
		onsaved?: () => Promise<void>;
	} = $props();

	const rows = $derived([...(promotion ? promotionRows(promotion) : []), ...planRows(plan, today)]);
	let editing = $state(false);

	async function saved() {
		editing = false;
		await onsaved();
	}
</script>

<section aria-label="Payoff plan: {plan.name}" class:named>
	{#if named || (promotion && editable)}
		<div class="head">
			{#if named}<h3>{plan.name}</h3>{/if}
			{#if promotion && editable && !editing}
				<Button variant="secondary" onclick={() => (editing = true)}>
					Edit promotion<span class="visually-hidden"> {plan.name}</span>
				</Button>
			{/if}
		</div>
	{/if}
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
	{#if promotion && editing}
		<PromotionEditForm {accountId} {promotion} onsaved={saved} oncancel={() => (editing = false)} />
	{/if}
</section>

<style>
	section {
		max-width: 560px;
	}
	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		margin-bottom: var(--space-2);
	}
	h3 {
		margin: 0;
		font-size: var(--text-sm);
	}
	/* A section on the card's Promotions tab: a 16px heading (page system 5.8). */
	.named h3 {
		font-size: var(--text-md);
		overflow-wrap: anywhere;
	}
	/* The row keeps the button's height while the form is open. */
	.named .head {
		min-height: 44px;
		margin-bottom: var(--space-3);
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
