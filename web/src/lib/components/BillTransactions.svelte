<script lang="ts">
	import TagTip from './TagTip.svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { billLinkControl } from '#lib/links.ts';
	import { formatCents } from '#lib/money.ts';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Section from './Section.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type BillLink = components['schemas']['BillLink'];

	// A bill's linked bank transactions, a section of the bill holding a
	// table, as every member of its group sees them: date, description, the
	// account's name and amount, nothing else of the account. People who can
	// edit the account get Undo on an automatic link and Unlink on another;
	// the server gives only them the transaction.
	// A settled month keeps its links, so it shows no control.
	let {
		links,
		settled,
		loses = null,
		onchanged
	}: {
		links: BillLink[];
		settled: boolean;
		/** What unlinking deletes that a person typed, for the split of one transaction. It asks first. */
		loses?: string | null;
		onchanged: () => void | Promise<void>;
	} = $props();

	let busy = $state<number | null>(null);
	let error = $state<{ id: number; text: string } | null>(null);

	let asking = $state<number | null>(null);
	let confirm = $state<ConfirmDialog>();

	function ask(id: number, from: HTMLElement) {
		if (busy !== null) return;
		if (!loses) {
			void unlink(id);
			return;
		}
		asking = id;
		void confirm?.show(from);
	}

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

<Section title="Transactions" id="bill-transactions-title">
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Date</th>
				<th scope="col">Description</th>
				<th scope="col" class="amt">Amount</th>
				<th scope="col" class="act"><span class="visually-hidden">Actions</span></th>
			</tr>
		</thead>
		<tbody>
			{#each links as l, i (l.transactionId ?? `snap-${i}`)}
				{const control = $derived(settled ? null : billLinkControl(l))}
				<tr>
					<td class="date">{formatDate(l.postedOn)}</td>
					<td class="desc">{l.description}<span class="note">{l.accountName}</span></td>
					<td class="amt">{formatCents(l.amountCents)}</td>
					<td class="act">
						<span class="controls">
							{#if l.automatic}<TagTip tag="Automatic">
									<span class="tag">Automatic</span>
								</TagTip>{/if}
							{#if control && l.transactionId != null}
								{const id = $derived(l.transactionId)}
								<Button
									variant="secondary"
									needsConnection
									disabled={busy !== null}
									onclick={(e) => ask(id, e.currentTarget as HTMLElement)}
								>
									{busy === id ? (control === 'Undo' ? 'Undoing' : 'Unlinking') : control}
								</Button>
							{/if}
						</span>
					</td>
				</tr>
				{#if error && error.id === l.transactionId}
					<tr class="below">
						<td colspan="4"><p class="error" role="alert">{error.text}</p></td>
					</tr>
				{/if}
			{/each}
		</tbody>
	</table>
</Section>

<ConfirmDialog
	bind:this={confirm}
	title="Unlink this transaction?"
	confirmLabel="Unlink"
	busyLabel="Unlinking"
	onconfirm={async () => {
		if (asking !== null) await unlink(asking);
	}}
>
	{#snippet body()}
		<p>This is the split of one transaction. The split is deleted, with {loses}.</p>
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	.controls {
		display: inline-flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
		gap: var(--space-2);
	}
	.tag {
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	tr.below > td {
		padding-top: 0;
	}
	tbody tr:has(+ tr.below) > td {
		border-bottom: none;
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
