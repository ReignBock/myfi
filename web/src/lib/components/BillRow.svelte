<script lang="ts">
	import { resolve } from '$app/paths';
	import type { components } from '#lib/api/schema.d.ts';
	import { formatCents, formatDifference, formatSplit } from '#lib/money.ts';
	import Avatar from './Avatar.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Bill = components['schemas']['Bill'];
	type Person = components['schemas']['Person'];

	// One bill on a phone: the payer, the payee and details, and the amounts.
	// The whole row opens the bill.
	let { bill, payer }: { bill: Bill; payer: Person | undefined } = $props();

	const difference = $derived(formatDifference(bill.actualCents, bill.expectedCents));
</script>

<a
	class="bill"
	href="{resolve('/(app)/bills/[id]', {
		id: String(bill.id)
	})}?group={bill.groupId}&month={bill.month}"
>
	<Avatar name={payer?.name ?? 'Unknown'} picture={payer?.pictureUrl} />
	<span class="main">
		<span class="payee">{bill.payee}</span>
		<span class="meta">
			{bill.billTypeName}, {formatSplit(bill.portions)}, {formatDate(bill.date)}
		</span>
		{#if bill.comment}
			<span class="note">{bill.comment}</span>
		{/if}
	</span>
	<span class="amt">
		{#if bill.actualCents != null}
			<span>{formatCents(bill.actualCents)}</span>
		{/if}
		{#if bill.expectedCents != null}
			<span class="exp">expected {formatCents(bill.expectedCents)}</span>
		{/if}
		{#if difference}
			<span class="diff">{difference}</span>
		{/if}
		{#if bill.overdue}
			<span class="diff">Overdue</span>
		{/if}
	</span>
</a>

<style>
	.bill {
		display: flex;
		gap: var(--space-3);
		align-items: flex-start;
		padding: var(--space-3) 0;
		color: var(--text);
		text-decoration: none;
	}
	.main {
		display: flex;
		flex: 1;
		flex-direction: column;
		min-width: 0;
	}
	.payee {
		font-weight: 600;
	}
	.meta,
	.exp {
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.note {
		margin-top: var(--space-2);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.amt {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		font-weight: 600;
		text-align: right;
	}
	.diff {
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
</style>
