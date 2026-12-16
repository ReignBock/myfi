<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { coverageRows, coverageTotals } from '#lib/savings.ts';
	import Card from './Card.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	type SavingsCoverage = components['schemas']['SavingsCoverage'];

	// Do savings cover the 0% payoffs? Every savings account the viewer can
	// see against every 0% payoff they can see, in date order, each paid from
	// what is left after the one before. The server does the check; the list
	// shows only when there is a payoff to check. Each change to version loads
	// it again, quietly: a new balance can change the answer.
	let { version = 0 }: { version?: number } = $props();

	let coverage = $state<SavingsCoverage | null>(null);
	let failure = $state<unknown>(null);
	let seq = 0;

	const rows = $derived(coverage ? coverageRows(coverage) : []);
	const totals = $derived(coverage ? coverageTotals(coverage) : null);
	const totalPredicted = $derived(coverage?.payoffs.some((p) => p.predicted) ?? false);

	$effect(() => {
		const quiet = version > 0;
		untrack(() => void load(quiet && coverage !== null));
	});

	async function load(quiet = false) {
		const s = ++seq;
		if (!quiet) {
			coverage = null;
			failure = null;
		}
		try {
			const got = await call(api.GET('/savings-coverage'));
			if (s !== seq) return;
			coverage = got;
			failure = null;
		} catch (e) {
			if (s === seq && !quiet) failure = e;
		}
	}
</script>

{#if failure}
	<section aria-labelledby="coverage-title">
		<Card>
			<h2 id="coverage-title">Do savings cover the 0% payoffs?</h2>
			<LoadFailed text="The payoffs could not be checked." error={failure} onretry={() => load()} />
		</Card>
	</section>
{:else if !coverage}
	<div class="stack" role="status" aria-label="Loading the payoffs">
		<Card>
			<div class="stack">
				<Skeleton class="short" />
				<Skeleton class="line" />
			</div>
		</Card>
	</div>
{:else if coverage.payoffs.length > 0 && totals}
	<section aria-labelledby="coverage-title">
		<Card>
			<h2 id="coverage-title">Do savings cover the 0% payoffs?</h2>
			<p class="muted">
				Payoffs in date order, each paid from what is left after the one before. Today's balance
				only.
			</p>
			<ul>
				{#each rows as row, i (coverage.payoffs[i]?.key)}
					<li>
						<span>
							{row.title}
							<span class="meta">{row.amountText} {row.byText}</span>
						</span>
						<span class="result">
							<span class:short-by={row.tone === 'short'} class:unknown={row.tone === 'unknown'}>
								{row.result}
							</span>
							{#if row.predicted}<span class="tag">Predicted</span>{/if}
						</span>
					</li>
				{/each}
				<li class="totals">
					<strong>
						{totals.payoffs}
						{#if totalPredicted}<span class="tag">Predicted</span>{/if}
					</strong>
					<strong>
						{totals.savings}
						{#if coverage.savingsPredicted}<span class="tag">Predicted</span>{/if}
					</strong>
				</li>
			</ul>
		</Card>
	</section>
{/if}

<style>
	p {
		margin: 0 0 var(--space-2);
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
		padding: var(--space-2) 0;
		font-size: var(--text-sm);
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.result {
		text-align: right;
	}
	.short-by {
		color: var(--attention);
		font-weight: 600;
	}
	.unknown {
		color: var(--muted);
	}
	.totals strong:last-child {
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
		white-space: nowrap;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.short) {
		width: 40%;
		height: var(--space-4);
	}
	.stack :global(.line) {
		height: var(--space-4);
	}
</style>
