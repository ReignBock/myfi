<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import Skeleton from './Skeleton.svelte';

	// The account the person pays a recurring bill from, shown only to its
	// payer. The bill's share comes out of that account in the finance day
	// look-ahead. choices are the person's checking and savings accounts they
	// can edit.
	let {
		recurringBillId,
		payee,
		choices
	}: {
		recurringBillId: number;
		payee: string;
		choices: { id: number; shownName: string }[];
	} = $props();

	let picked = $state<string | null>(null);
	let failed = $state(false);
	let busy = $state(false);
	let error = $state('');
	let saved = $state(false);

	$effect(() => {
		const id = recurringBillId;
		untrack(() => void load(id));
	});

	async function load(id: number) {
		failed = false;
		try {
			const r = await call(
				api.GET('/recurring-bills/{recurringBillId}/paid-from', {
					params: { path: { recurringBillId: id } }
				})
			);
			picked = r.accountId != null ? String(r.accountId) : '';
		} catch {
			failed = true;
		}
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy || picked === null) return;
		busy = true;
		error = '';
		saved = false;
		try {
			await call(
				api.PUT('/recurring-bills/{recurringBillId}/paid-from', {
					params: { path: { recurringBillId } },
					body: { accountId: picked === '' ? null : Number(picked) }
				})
			);
			saved = true;
		} catch (err) {
			error = problemText(err, 'The paying account could not be saved. Try again.');
		} finally {
			busy = false;
		}
	}
</script>

{#if failed}
	<p class="error" role="alert">The paying account could not be loaded.</p>
	<div><Button variant="secondary" onclick={() => load(recurringBillId)}>Try again</Button></div>
{:else if picked === null}
	<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
{:else}
	<form class="paid-from" onsubmit={save} novalidate>
		<Field label="Paid from">
			{#snippet input({ id })}
				<select {id} bind:value={picked} onchange={() => (saved = false)}>
					<option value="">Your default paying account</option>
					{#each choices as a (a.id)}
						<option value={String(a.id)}>{a.shownName}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		<Button type="submit" variant="secondary" needsConnection disabled={busy}>
			<span aria-hidden="true">{busy ? 'Saving' : 'Save'}</span>
			<span class="visually-hidden">Save {payee} paid from</span>
		</Button>
	</form>
	{#if saved}<p role="status">Saved.</p>{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
{/if}

<style>
	.paid-from {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: var(--space-2);
	}
	p {
		margin: 0;
		font-size: var(--text-sm);
	}
	.error {
		color: var(--attention);
	}
</style>
