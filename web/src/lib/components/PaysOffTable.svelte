<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { paysOffHelp } from '#lib/help.ts';
	import { accountHref } from '#lib/hrefs.ts';
	import { paysOffRows } from '#lib/savingsDeposit.ts';
	import Section from './Section.svelte';
	import WordTag from './WordTag.svelte';

	// The 0% promotions that a savings account pays off, by their Pay off by date, each
	// with its Savings cover. A promotion that the person cannot see has no name or link.
	let { payoffs }: { payoffs: components['schemas']['CoveragePayoff'][] } = $props();
</script>

<Section title="Pays off" id="pays-off" help={paysOffHelp}>
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Promotion</th>
				<th scope="col">Pay off by</th>
				<th scope="col">Savings cover</th>
				<th scope="col" class="amt">Payoff amount</th>
			</tr>
		</thead>
		<tbody>
			{#each paysOffRows(payoffs) as p (p.key)}
				<tr>
					<td class="desc">
						{#if p.accountId != null}
							<a href={accountHref(p.accountId, p.card ? '?tab=promotions' : '')}>{p.name}</a>
						{:else}{p.name}{/if}{#if p.card}<span class="note">{p.card}</span>{/if}
					</td>
					<td class="date">{p.on}</td>
					<td class={{ short: p.short }}>
						{#if p.coverPredicted}<WordTag tag="Estimate" before />{/if}<span>{p.cover}</span>
					</td>
					<td class="amt">
						{#if p.predicted}<WordTag tag="Estimate" before />{/if}{p.amount}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
</Section>

<style>
	.short {
		color: var(--attention);
	}
	/* On a phone a long name breaks and a tag goes above its amount. */
	@media (max-width: 1023px) {
		.desc {
			min-width: 5rem;
			overflow-wrap: anywhere;
		}
		table .amt {
			white-space: normal;
		}
	}
</style>
