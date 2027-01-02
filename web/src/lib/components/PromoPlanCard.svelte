<script lang="ts">
	import HelpTip from './HelpTip.svelte';
	import PayoffAccountPrompt from './PayoffAccountPrompt.svelte';
	import WordTag from './WordTag.svelte';
	import Button from './Button.svelte';
	import Skeleton from './Skeleton.svelte';
	import PromotionEditForm from './PromotionEditForm.svelte';
	import type { FigureData } from '#lib/accountFigures.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { planRows, promotionRows } from '#lib/promoPlan.ts';

	type PromoPlan = components['schemas']['PromoPlan'];
	type Promotion = components['schemas']['Promotion'];

	// One 0% promotion's payoff plan: the end date, the days left, the
	// payoff date, the amount to pay off then, what is owed today, and the
	// back-interest if a balance is left at the end. Every estimate carries
	// its tag. named shows the promotion's name as a section heading, for a
	// card's Promotions tab. A promotion inside a card also shows its
	// purchase, payment and later rate first, its Savings cover last, and with
	// edit rights offers Edit promotion (its name and payoff) and asks for the
	// payoff account it waits for.
	let {
		plan,
		today,
		currency,
		named = false,
		promotion,
		cover,
		accountId = 0,
		editable = false,
		onsaved = async () => {}
	}: {
		plan: PromoPlan;
		today: string;
		/** The account's currency, such as USD. */
		currency: string;
		named?: boolean;
		promotion?: Promotion;
		/** Savings cover of a promotion inside a card, when it has one. */
		cover?: FigureData;
		accountId?: number;
		editable?: boolean;
		onsaved?: () => Promise<void>;
	} = $props();

	const rows = $derived([
		...(promotion ? promotionRows(promotion, currency) : []),
		...planRows(plan, today, currency)
	]);
	let editing = $state(false);
</script>

<section aria-label="Payoff plan: {plan.name}" class={{ named }}>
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
	{#if promotion && editable && plan.pickPayoffAccount}
		<div class="ask">
			<PayoffAccountPrompt
				{accountId}
				promotionId={promotion.id}
				about={promotion.name}
				{onsaved}
			/>
		</div>
	{/if}
	<dl>
		{#each rows as r (r.label)}
			<div class="row">
				<dt>{r.label}</dt>
				<dd>
					{#if r.tag}<WordTag tag={r.tag} before />{/if}
					<span>{r.value}</span>
				</dd>
			</div>
		{/each}
		{#if cover}
			<div class="row">
				<dt>
					{cover.label}{#if cover.help}<HelpTip
							label={cover.label}
							parts={cover.help}
							inline
						/>{/if}
				</dt>
				{#if cover.loading}
					<dd role="status" aria-label="Loading"><Skeleton class="cover-loading" /></dd>
				{:else}
					<dd>
						{#if cover.tag}<WordTag tag={cover.tag} before />{/if}{cover.value}{#if cover.note}<span
								class="note"
							>
								{cover.note}
							</span>{/if}
					</dd>
				{/if}
			</div>
		{/if}
	</dl>
	{#if promotion && editing}
		<PromotionEditForm
			{accountId}
			{currency}
			{promotion}
			payoffAccount={plan.payoffAccount}
			{onsaved}
			ondone={() => (editing = false)}
		/>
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
	/* A section on the card's Promotions tab: a 16px heading. */
	.named h3 {
		font-size: var(--text-md);
		overflow-wrap: anywhere;
	}
	/* The row keeps the button's height while the form is open. */
	.named .head {
		min-height: 44px;
		margin-bottom: var(--space-3);
	}
	.ask {
		margin-bottom: var(--space-2);
	}
	.note {
		display: block;
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 400;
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
	/* As tall as a value and its note. */
	dd :global(.cover-loading) {
		width: 120px;
		height: 40px;
	}
</style>
