<script lang="ts">
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { billLinkControl } from '#lib/links.ts';
	import { formatCents } from '#lib/money.ts';
	import Button from './Button.svelte';
	import Card from './Card.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type BillLink = components['schemas']['BillLink'];

	// A bill's linked bank transactions, as every member of its group sees
	// them: date, amount, description and the account's name, nothing else of
	// the account. People who can edit the account get Undo on an automatic
	// link and Unlink on another; the server gives only them the transaction.
	// A settled month keeps its links, so it shows no control.
	let {
		links,
		settled,
		onchanged
	}: {
		links: BillLink[];
		settled: boolean;
		onchanged: () => void | Promise<void>;
	} = $props();

	let busy = $state<number | null>(null);
	let error = $state<{ id: number; text: string } | null>(null);

	async function unlink(id: number) {
		if (busy !== null) return;
		busy = id;
		error = null;
		try {
			await call(
				api.DELETE('/transactions/{transactionId}/links', {
					params: { path: { transactionId: id } }
				})
			);
			await onchanged();
		} catch (e) {
			error = { id, text: problemText(e, 'The link could not be removed. Try again.') };
		} finally {
			busy = null;
		}
	}
</script>

<section aria-labelledby="bill-transactions-title">
	<Card>
		<h2 id="bill-transactions-title">Transactions</h2>
		<ul>
			{#each links as l, i (l.transactionId ?? `snap-${i}`)}
				{@const control = settled ? null : billLinkControl(l)}
				<li>
					<div class="line">
						<span class="name">
							{l.description}
							<span class="meta">{formatDate(l.postedOn)}, {l.accountName}</span>
						</span>
						<span class="amount">{formatCents(l.amountCents)}</span>
					</div>
					{#if l.automatic || control}
						<p class="controls">
							{#if l.automatic}<span class="tag">Automatic</span>{/if}
							{#if control && l.transactionId != null}
								{@const id = l.transactionId}
								<Button
									variant="secondary"
									needsConnection
									disabled={busy !== null}
									onclick={() => unlink(id)}
								>
									{busy === id ? (control === 'Undo' ? 'Undoing' : 'Unlinking') : control}
								</Button>
							{/if}
						</p>
					{/if}
					{#if error && error.id === l.transactionId}
						<p class="error" role="alert">{error.text}</p>
					{/if}
				</li>
			{/each}
		</ul>
	</Card>
</section>

<style>
	section {
		margin-top: var(--space-3);
	}
	h2 {
		margin-bottom: var(--space-2);
	}
	p {
		margin: 0;
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.line {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
	}
	.name {
		font-weight: 600;
	}
	.meta {
		display: block;
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.amount {
		white-space: nowrap;
	}
	.controls {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
	}
	.tag {
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (min-width: 768px) {
		section {
			max-width: 480px;
		}
	}
</style>
