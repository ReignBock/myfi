<script lang="ts">
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { exactDollars } from '#lib/expectedMatch.ts';
	import { pickText } from '#lib/savings.ts';
	import Button from './Button.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type InterestPick = components['schemas']['InterestPick'];
	type Transaction = components['schemas']['Transaction'];

	// The transaction myFi treats as interest. A synced account keeps one
	// pick: the person picks the bank's interest payment from the account's
	// recent money in, and myFi counts transactions with the same words as
	// interest. Change picks another; Clear removes the pick. A manual
	// account has no pick: each payment is marked in Transactions.
	let {
		accountId,
		manual,
		pick,
		editable,
		onsaved
	}: {
		accountId: number;
		manual: boolean;
		pick: InterestPick | undefined;
		editable: boolean;
		onsaved: () => Promise<void>;
	} = $props();

	const uid = $props.id();
	let picking = $state(false);
	let candidates = $state<Transaction[] | null>(null);
	let failure = $state<unknown>(null);
	let chosen = $state<number | null>(null);
	let busy = $state<'save' | 'clear' | null>(null);
	let error = $state('');

	// Synced, posted money in: what the bank's interest payment can be.
	async function loadCandidates() {
		candidates = null;
		failure = null;
		try {
			const page = await call(
				api.GET('/accounts/{accountId}/transactions', { params: { path: { accountId } } })
			);
			candidates = page.transactions.filter(
				(t) => t.source === 'synced' && !t.pending && t.amountCents > 0
			);
			chosen = candidates.find((t) => t.interest)?.id ?? candidates[0]?.id ?? null;
		} catch (e) {
			failure = e;
		}
	}

	function start() {
		picking = true;
		error = '';
		void loadCandidates();
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy || chosen == null) return;
		busy = 'save';
		error = '';
		try {
			await call(
				api.PUT('/accounts/{accountId}/interest-pick', {
					params: { path: { accountId } },
					body: { transactionId: chosen }
				})
			);
			picking = false;
			await onsaved();
		} catch (err) {
			error = problemText(err, 'The interest payment could not be saved. Try again.');
		} finally {
			busy = null;
		}
	}

	async function clear() {
		if (busy) return;
		busy = 'clear';
		error = '';
		try {
			await call(
				api.DELETE('/accounts/{accountId}/interest-pick', { params: { path: { accountId } } })
			);
			await onsaved();
		} catch (err) {
			error = problemText(err, 'The interest payment could not be cleared. Try again.');
		} finally {
			busy = null;
		}
	}
</script>

{#if manual}
	<p class="muted">
		On a manual account, mark each interest payment in Transactions with Mark as interest.
	</p>
{:else if picking}
	<form onsubmit={save} novalidate>
		<fieldset>
			<legend>Pick the bank's interest payment</legend>
			{#if failure}
				<LoadFailed
					text="The transactions could not be loaded."
					error={failure}
					onretry={loadCandidates}
				/>
			{:else if !candidates}
				<div class="stack" role="status" aria-label="Loading">
					{#each [1, 2, 3] as n (n)}<Skeleton class="line" />{/each}
				</div>
			{:else if candidates.length === 0}
				<p class="muted">No money in has posted yet. Pick it once the interest posts.</p>
			{:else}
				{#each candidates as t (t.id)}
					<label class="choice">
						<input type="radio" name="{uid}-pick" value={t.id} bind:group={chosen} />
						<span>
							{t.description}
							<span class="meta">{formatDate(t.postedOn)}, {exactDollars(t.amountCents)}</span>
						</span>
					</label>
				{/each}
			{/if}
		</fieldset>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={busy !== null} onclick={() => (picking = false)}>
				Cancel
			</Button>
			<Button type="submit" needsConnection disabled={busy !== null || chosen == null}>
				{busy === 'save' ? 'Saving' : 'Use this one'}
			</Button>
		</div>
	</form>
{:else}
	<p class:muted={!pick}>
		{pick
			? pickText(pick)
			: "Pick the bank's interest payment once, and myFi marks the ones like it."}
	</p>
	{#if editable}
		<div class="buttons">
			<Button variant="secondary" onclick={start}>{pick ? 'Change' : 'Pick the payment'}</Button>
			{#if pick}
				<Button variant="secondary" needsConnection disabled={busy !== null} onclick={clear}>
					{busy === 'clear' ? 'Clearing' : 'Clear'}
				</Button>
			{/if}
		</div>
	{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
{/if}

<style>
	p {
		margin: 0;
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		margin: 0;
		padding: 0;
		border: none;
	}
	legend {
		margin-bottom: var(--space-1);
		font-size: var(--text-sm);
		font-weight: 600;
	}
	.choice {
		display: flex;
		align-items: flex-start;
		gap: var(--space-2);
		min-height: 44px;
		padding: var(--space-1) 0;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.line) {
		height: var(--space-4);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
