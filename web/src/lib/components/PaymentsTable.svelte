<script lang="ts">
	import TagTip from './TagTip.svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { formatCents } from '#lib/money.ts';

	type AccountPayment = components['schemas']['PaymentLink'];

	// The payments linked to an account, from the accounts they were paid
	// from, as a table: date, the paying account with its description, and
	// the amount, tagged Automatic when myFi linked it.
	let { payments }: { payments: AccountPayment[] } = $props();
</script>

{#if payments.length === 0}
	<p class="muted">No payments linked yet.</p>
{:else}
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Date</th>
				<th scope="col">From</th>
				<th scope="col" class="amt">Amount</th>
			</tr>
		</thead>
		<tbody>
			{#each payments as p, i (`${p.postedOn} ${p.transactionId ?? i}`)}
				<tr>
					<td class="date">{formatDate(p.postedOn)}</td>
					<td class="desc">{p.accountName}<span class="note">{p.description}</span></td>
					<td class="amt">
						{formatCents(p.amountCents)}{#if p.automatic}<TagTip tag="Automatic">
								<span class="tag">Automatic</span>
							</TagTip>{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/if}

<style>
	.muted {
		margin: 0;
		color: var(--muted);
	}
	.tag {
		margin-left: var(--space-2);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
</style>
